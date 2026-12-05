// TestGalleryGlobalPanelsBrowser: end-to-end Chromium acceptance for the
// 3-section gallery rail, global pinned panels, warm-swap preservation,
// history/remote capability placeholders, multi-tab SSE sync, drag-to-pin
// eligibility, Symmetric Move (.lmenu Promote/Demote), .gal-plus launcher &
// presets, and < 1100px narrow transitions.
// Set WS_GALLERY_GLOBAL_CAPTURES=<dir> to also save visual review screenshots.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { runSafetyScenarios } = require('./gallery-global-panels-safety.browser.cjs');

const [base, lanBase, webBase, projectDir] = process.argv.slice(2);
const capturesDir = process.env.WS_GALLERY_GLOBAL_CAPTURES || '';
const GLOBAL_KEY = 'ws.dashboard.bgal.global';
const STORE_PREFIX = 'ws.dashboard.cards.';
const TID = 'term-gal-global-1';
const BASELINE = /favicon|\/tracker\/stores|\/tickets\/graph|\/api\/voice\/capabilities|frame-ancestors.*\[::1\]/;

const sleep = ms => new Promise(r => setTimeout(r, ms));
async function until(fn, label, ms = 12000) {
  const end = Date.now() + ms;
  let lastErr = null;
  while (Date.now() < end) {
    try { const v = await fn(); if (v) return v; } catch (e) { lastErr = e; }
    await sleep(30);
  }
  throw new Error('timed out: ' + label + (lastErr ? ' (' + lastErr.message + ')' : ''));
}

const waitCount = (loc, n, label, ms) => until(() => loc.count().then(c => c === n), label, ms);
const waitPos = (page, val, label) => until(() => page.locator('#bgal').getAttribute('data-pos').then(v => v === String(val)), label);
const gDot = (page, id) => page.locator(id ? `.gal-dot.global[data-global="${id}"]` : '#bgal .gal-dot.global');
const gPage = (page, id) => page.locator(`.gal-global-page[data-global="${id}"]`);
const sDots = page => page.locator('#bgal .gal-dot.page');
const plusDot = page => page.locator('#bgal .gal-dot.empty');
// One column (< 1100px) hides the rail; the conversation strip's right group
// mirrors its dots (copies of the rail's classes and data attributes).
const mirror = (page, sel) => page.locator('#conv-right-group ' + sel);
const newCtx = (browser, width = 2560, height = 1000) =>
  browser.newContext({ viewport: { width, height }, locale: 'en-US', reducedMotion: 'reduce' });

const badConsole = m => m.type() === 'error' && !BASELINE.test(m.text() + ' ' + ((m.location && m.location().url) || ''));

async function routeTerminal(ctx) {
  await ctx.route(/\/s\/[^/]+\/terminals(\?.*)?$/, r => r.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify(r.request().method() === 'GET' ? { terminals: [] } : { id: TID, cwd: projectDir, started_at: 2 })
  }));
  await ctx.routeWebSocket(new RegExp('/terminals/' + TID + '/ws'), ws => {
    ws.onMessage(() => {});
    ws.send(JSON.stringify({ t: 'hello' }));
  });
}

async function waitFrame(tab) {
  const loc = tab.locator('iframe.sframe.on');
  await loc.waitFor({ state: 'attached', timeout: 15000 });
  return until(async () => {
    const h = await loc.elementHandle();
    const frame = h && await h.contentFrame();
    if (!frame || frame.isDetached()) return false;
    const ready = await frame.evaluate(() => !!(window.WsCards && window.WsCards.gallery && window.WsCards.gallery() && document.querySelector('#bgal .gal-group-global')));
    return ready ? frame : false;
  }, 'sframe.on mounted with global gallery', 15000);
}

async function openShell(ctx, origin, rid) {
  const tab = await ctx.newPage(), errors = [];
  tab.on('pageerror', e => errors.push('pageerror: ' + e.message));
  tab.on('console', m => { if (badConsole(m)) errors.push('console: ' + m.text() + ' ' + ((m.location && m.location().url) || '')); });
  await tab.goto(origin + '/s/' + encodeURIComponent(rid), { waitUntil: 'domcontentloaded' });
  return { tab, page: await waitFrame(tab), errors };
}

async function reloadShell(tab) {
  await tab.reload({ waitUntil: 'domcontentloaded' });
  return waitFrame(tab);
}

async function seedStorage(ctx, entries) {
  await ctx.addInitScript(map => {
    try { for (const [k, v] of Object.entries(map)) localStorage.setItem(k, typeof v === 'string' ? v : JSON.stringify(v)); } catch (e) {}
  }, entries);
}

const apiGet = page => page.evaluate(async () => {
  const r = await fetch('/api/gallery/global-panels', { credentials: 'same-origin', cache: 'no-store' });
  return { status: r.status, body: await r.json() };
});

const apiPost = (page, payload) => page.evaluate(async body => {
  const r = await fetch('/api/gallery/global-panels', {
    method: 'POST', credentials: 'same-origin', cache: 'no-store',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
  });
  return { status: r.status, body: await r.json().catch(() => null) };
}, payload);

async function clearDaemonState(page) {
  const { body } = await apiGet(page);
  for (const p of (body.panels || [])) await apiPost(page, { action: 'remove', id: p.id });
  for (const pr of (body.presets || [])) await apiPost(page, { action: 'preset_remove', id: pr.id });
  await until(async () => { const c = (await apiGet(page)).body; return !c.panels.length && !c.presets.length; }, 'daemon cleared');
}

const webHits = async () => (await (await fetch(webBase + '/hits')).json()).hits;
const railOrder = page => page.evaluate(() =>
  [...document.querySelector('#bgal .gal-dots').children].map(el => (el.classList.contains('gal-dot-wrap') ? el.querySelector('.gal-dot') : el).className.split(/\s+/).filter(c => c !== 'active' && c !== 'on').join('.')));

const pinScratchpad = (page, title, text, show) => page.evaluate(({ title, text, show }) => {
  const c = window.WsCards.open('scratchpad', { title, text });
  c.pin(true);
  if (show) c.show();
}, { title, text, show: !!show });

async function gripInTab(loc) {
  await loc.scrollIntoViewIfNeeded();
  const found = await loc.evaluate(el => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => {
    const r = el.getBoundingClientRect(), y = r.top + r.height / 2, good = [];
    for (let x = r.left + 4; x < r.right - 4; x += 4) {
      const hit = document.elementFromPoint(x, y);
      if (hit && el.contains(hit) && !hit.closest('button, a, input, textarea, select, summary, label, .topic-state')) good.push(x);
    }
    const want = r.left + Math.min(48, r.width / 3);
    good.sort((a, b) => Math.abs(a - want) - Math.abs(b - want));
    done(good.length ? { dx: good[0] - r.left, dy: r.height / 2 } : null);
  }))));
  const box = await loc.boundingBox();
  assert.ok(box && found, 'grip locator has non-control drag point');
  return { x: box.x + found.dx, y: box.y + found.dy };
}

async function centerInTab(loc) {
  const box = await loc.boundingBox();
  assert.ok(box, 'locator has boundingBox');
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

async function dragMouse(tab, from, to, during) {
  await tab.mouse.move(from.x, from.y);
  await tab.mouse.down();
  await tab.mouse.move(from.x + 12, from.y + 4, { steps: 3 });
  await tab.mouse.move(to.x, to.y, { steps: 8 });
  const out = during ? await during() : null;
  await tab.mouse.up();
  return out;
}

async function swapToSession(tab, page, rid) {
  await tab.evaluate(id => {
    document.querySelector('iframe.sframe.on').contentWindow.postMessage(
      { wsShell: 'swap', rid: id, path: '/s/' + id, hash: '', anchor: '' }, location.origin);
  }, rid);
  await page.waitForFunction(id => window.WsSessionState && window.WsSessionState().rid === id, rid, { timeout: 15000 });
}

async function capture(tab, name) {
  if (!capturesDir) return;
  fs.mkdirSync(capturesDir, { recursive: true });
  const dest = path.join(capturesDir, name);
  await tab.screenshot({ path: dest, fullPage: false });
  console.log('captured: ' + dest);
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const passed = [];
  try {
    // 1. 3-section rail DOM ordering (wide & narrow) + empty global drop slot
    {
      const ctx = await newCtx(browser);
      const { tab, page, errors } = await openShell(ctx, base, 'livesession');
      await clearDaemonState(page);

      await waitCount(page.locator('#bgal .gal-group-global .gal-global-drop-empty[data-global-drop="1"]'), 1, 'empty global drop slot');
      assert.deepEqual(await railOrder(page), ['gal-dot.empty', 'gal-sep', 'gal-group-global', 'gal-sep.gal-sep-sys', 'gal-group-sys'], 'wide empty rail order');

      await pinScratchpad(page, 'Sec1', 's');
      assert.equal((await apiPost(page, { action: 'add', kind: 'scratchpad', title: 'Glob1', data: { text: 'g' } })).status, 200);
      await waitCount(gDot(page), 1, 'global dot appeared');
      assert.deepEqual(await railOrder(page), ['gal-dot.page', 'gal-dot.empty', 'gal-sep', 'gal-group-global', 'gal-sep.gal-sep-sys', 'gal-group-sys'], 'wide 3-section rail order');

      await tab.setViewportSize({ width: 960, height: 800 });
      await waitCount(page.locator('#bgal .gal-dot.main'), 1, 'narrow home dot');
      assert.deepEqual(await railOrder(page), ['gal-dot.main', 'gal-dot.page', 'gal-dot.empty', 'gal-sep', 'gal-group-global', 'gal-sep.gal-sep-sys', 'gal-group-sys'], 'narrow 3-section rail order');
      assert.deepEqual(errors, [], 'scenario 1 zero errors');
      passed.push('1. 3-section rail DOM ordering (wide, empty global drop slot, narrow)');
      await ctx.close();
    }

    // 2. Session<->Global switching & (2276) active-page precedence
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

      // 2a: Wide cold mount restores ws.dashboard.bgal.global when gal.active is null.
      {
        const ctx = await newCtx(browser);
        await seedStorage(ctx, { [GLOBAL_KEY]: gpId, [STORE_PREFIX + 'livesession']: emptyStore });
        const { page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2a wide cold mount restores global');
        assert.equal(await page.locator(`.gal-dot.global[data-global="${gpId}"].active`).count(), 1);
        assert.deepEqual(errors, [], '2a zero errors');
        await ctx.close();
      }

      // 2b: Wide cold mount yields to non-null gal.active; clicks toggle GLOBAL_KEY.
      {
        const ctx = await newCtx(browser);
        await seedStorage(ctx, { [GLOBAL_KEY]: gpId, [STORE_PREFIX + 'livesession']: topicStore('alpha') });
        const { page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(gDot(page, gpId), 1, '2b global loaded');
        assert.equal(await page.locator('#bgal').getAttribute('data-pos'), '0', '2b session page p1 wins');
        assert.equal(await page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`).count(), 0);
        await gDot(page, gpId).click();
        await waitCount(page.locator(`.gal-global-page[data-global="${gpId}"][data-active]`), 1, '2b click switches to global');
        assert.equal(await page.evaluate(k => localStorage.getItem(k), GLOBAL_KEY), gpId);
        await sDots(page).first().click();
        await waitPos(page, 0, '2b click switches back to session');
        assert.equal(await page.evaluate(k => localStorage.getItem(k), GLOBAL_KEY), null);
        assert.deepEqual(errors, [], '2b zero errors');
        await ctx.close();
      }

      // 2c: Narrow (< 1100px) cold mount ignores GLOBAL_KEY and opens on Home (-1).
      {
        const ctx = await newCtx(browser, 960, 800);
        await seedStorage(ctx, { [GLOBAL_KEY]: gpId, [STORE_PREFIX + 'livesession']: emptyStore });
        const { page, errors } = await openShell(ctx, base, 'livesession');
        await waitCount(mirror(page, `.gal-dot.global[data-global="${gpId}"]`), 1, '2c global loaded in the one-column strip');
        assert.equal(await page.evaluate(() => getComputedStyle(document.querySelector('#bgal > .gal-rail')).display), 'none', '2c one column hides the rail');
        assert.equal(await page.locator('#bgal').getAttribute('data-pos'), '-1', '2c narrow opens on Home');
        assert.equal(await page.locator('#bgal .gal-dot.main.active').count(), 1);
        assert.deepEqual(errors, [], '2c zero errors');
        await ctx.close();
      }

      // 2d: Warm session swap retains actively viewed globalActive despite incoming gal.active.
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
      passed.push('2. Session<->Global switching & (2276) active-page precedence (wide/narrow/warm-swap)');
    }

    // 3. Warm session swap preserving live global panels (web/explorer/preview/scratchpad)
    let webId = '', expId = '', prevId = '', spId = '';
    {
      const ctx = await newCtx(browser);
      const { tab, page, errors } = await openShell(ctx, base, 'livesession');
      await clearDaemonState(page);
      await fetch(webBase + '/reset');

      webId = (await apiPost(page, { action: 'add', kind: 'web', title: 'Local Web', data: { url: webBase + '/app' } })).body.panel.id;
      expId = (await apiPost(page, { action: 'add', kind: 'explorer', title: 'Project', data: { root: projectDir, dir: '' } })).body.panel.id;
      prevId = (await apiPost(page, { action: 'add', kind: 'preview', title: 'hello.txt', data: { root: projectDir, path: 'hello.txt' } })).body.panel.id;
      spId = (await apiPost(page, { action: 'add', kind: 'scratchpad', title: 'Swap Memo', data: { text: 'survives warm swap' } })).body.panel.id;
      await pinScratchpad(page, 'Outgoing Card', 'livesession private note');
      await waitCount(gDot(page), 4, '4 global dots mounted');

      await gDot(page, expId).click();
      await gPage(page, expId).locator('.fentry[data-entry="hello.txt"]').waitFor({ state: 'visible', timeout: 10000 });

      await gDot(page, prevId).click();
      await until(async () => (await gPage(page, prevId).locator('.pv-txt').textContent().catch(() => '')).includes('Global panel preview hello sentinel'), 'global preview loaded hello.txt');

      await gDot(page, spId).click();
      assert.equal(await gPage(page, spId).locator('textarea.sp-body').inputValue(), 'survives warm swap');

      await gDot(page, webId).click();
      await until(async () => (await webHits()) >= 1 && await gPage(page, webId).locator('iframe').count() >= 1, 'global web iframe loaded');
      await until(async () => {
        const oh = await gPage(page, webId).locator('iframe').first().elementHandle();
        const outer = oh && await oh.contentFrame();
        if (!outer) return false;
        const ih = await outer.locator('iframe').first().elementHandle().catch(() => null);
        const inner = ih ? await ih.contentFrame() : outer;
        return inner && (await inner.locator('#web-sentinel').textContent().catch(() => '')).includes('Global Web Target');
      }, 'global web target sentinel rendered');
      const hitsBeforeSwap = await webHits();
      await page.evaluate(id => {
        window.__savedGlobalWebIframe = document.querySelector(`.gal-global-page[data-global="${id}"] iframe`);
        window.__swapDocMarker = 'same-doc';
      }, webId);

      // Warm swap livesession -> livepeer.
      await swapToSession(tab, page, 'livepeer');
      assert.equal(await page.evaluate(() => window.__swapDocMarker), 'same-doc', 'warm swap kept document');
      assert.equal(await page.evaluate(id => {
        const ifr = document.querySelector(`.gal-global-page[data-global="${id}"] iframe`);
        return ifr === window.__savedGlobalWebIframe && ifr.isConnected;
      }, webId), true, 'global web iframe identity preserved on swap to livepeer');
      assert.equal(await webHits(), hitsBeforeSwap, 'global web iframe did NOT reload on swap to livepeer');

      await gDot(page, expId).click();
      await gPage(page, expId).locator('.fentry[data-entry="hello.txt"]').waitFor({ state: 'visible', timeout: 5000 });
      await gDot(page, prevId).click();
      assert.ok((await gPage(page, prevId).locator('.pv-txt').textContent()).includes('Global panel preview hello sentinel'));
      await gDot(page, spId).click();
      assert.equal(await gPage(page, spId).locator('textarea.sp-body').inputValue(), 'survives warm swap');

      // Warm swap back livepeer -> livesession: web intact & outgoing session card restored.
      await gDot(page, webId).click();
      await swapToSession(tab, page, 'livesession');
      assert.equal(await page.evaluate(id => {
        const ifr = document.querySelector(`.gal-global-page[data-global="${id}"] iframe`);
        return ifr === window.__savedGlobalWebIframe && ifr.isConnected;
      }, webId), true, 'global web iframe identity preserved on return swap');
      assert.equal(await webHits(), hitsBeforeSwap, 'global web iframe did NOT reload on return swap');
      await sDots(page).first().click();
      await until(async () => (await page.locator('#bgal .gal-page[data-active] textarea.sp-body').inputValue().catch(() => '')) === 'livesession private note', 'outgoing session card preserved');
      assert.deepEqual(errors, [], 'scenario 3 zero errors');
      passed.push('3. Warm session swap preserves live web/explorer/preview/scratchpad + iframe identity & outgoing session cards');
      await ctx.close();
    }

    // 4. Unavailable-capability placeholders: history session & remote/LAN viewer
    {
      // 4a: History session (data-mode="history", local writable=true).
      const hCtx = await newCtx(browser, 1440, 900);
      const { tab: hTab, page, errors } = await openShell(hCtx, base, 'histsession');
      assert.equal(await page.evaluate(() => document.documentElement.getAttribute('data-mode')), 'history', '4a history mode');
      await waitCount(gDot(page), 4, '4a 4 global dots on history');
      for (const id of [webId, expId, prevId]) {
        await gDot(page, id).click();
        await gPage(page, id).locator('.gal-global-unavail[data-reason="history"]').waitFor({ state: 'visible', timeout: 5000 });
        assert.equal(await gPage(page, id).locator('iframe').count(), 0, '4a no live iframe in history');
      }
      await gDot(page, spId).click();
      const spBody = gPage(page, spId).locator('textarea.sp-body');
      assert.equal(await spBody.evaluate(el => el.readOnly), false, '4a scratchpad editable');
      await spBody.fill('edited on history page');
      await spBody.blur();
      await until(async () => {
        const cur = (await apiGet(page)).body.panels.find(p => p.id === spId);
        return cur && cur.data && cur.data.text === 'edited on history page';
      }, '4a scratchpad persisted from history');
      await gPage(page, spId).locator('button.bc-menu').click();
      await page.locator('.lmenu.gal-card-menu').waitFor({ state: 'visible' });
      assert.equal(await page.locator('.lmenu.gal-card-menu [data-act="demote"]').count(), 0, '4a Demote absent on history');
      assert.equal(await page.locator('.lmenu.gal-card-menu [data-act="remove"]').count(), 1, '4a Remove present on history');
      await hTab.keyboard.press('Escape');
      assert.deepEqual(errors, [], '4a zero errors');
      await hCtx.close();

      // 4b: Remote/LAN viewer (!data-sysopen, writable: false).
      const lCtx = await newCtx(browser, 1440, 900);
      const { page: lp, errors: lErr } = await openShell(lCtx, lanBase, 'livesession');
      assert.equal(await lp.evaluate(() => document.documentElement.hasAttribute('data-sysopen')), false, '4b no data-sysopen');
      await waitCount(gDot(lp), 4, '4b 4 global dots on remote');
      assert.equal(await lp.locator('#bgal .gal-dot-wrap:has(.gal-dot.global) .gal-dot-close:visible').count(), 0, 'remote global dots have no writable close badge');
      for (const id of [webId, expId, prevId]) {
        await gDot(lp, id).click();
        await gPage(lp, id).locator('.gal-global-unavail[data-reason="remote"]').waitFor({ state: 'visible', timeout: 5000 });
        assert.equal(await gPage(lp, id).locator('button.bc-menu').isVisible(), false, '4b menu hidden on remote');
      }
      await gDot(lp, spId).click();
      assert.equal(await gPage(lp, spId).locator('textarea.sp-body').inputValue(), 'edited on history page');
      assert.equal(await gPage(lp, spId).locator('textarea.sp-body').evaluate(el => el.readOnly), true, '4b scratchpad readOnly');
      assert.equal(await gPage(lp, spId).locator('input.sp-title').evaluate(el => el.readOnly), true, '4b title readOnly');
      assert.equal(await gPage(lp, spId).locator('button.bc-menu').isVisible(), false, '4b scratchpad menu hidden');
      await plusDot(lp).click();
      assert.equal(await lp.locator('#bgal .gal-plus .gl-target-btn[data-target="global"]').isDisabled(), true, '4b Global target disabled');
      assert.equal(await lp.locator('#bgal .gal-plus [data-preset-add]').isVisible(), false, '4b Save Preset hidden');
      assert.equal(await lp.locator('#bgal .gal-plus [data-preset-remove]').count(), 0, '4b preset remove absent');
      assert.deepEqual(lErr, [], '4b zero errors');
      await lCtx.close();
      passed.push('4. Unavailable-capability placeholders (history + remote/LAN read-only gating)');
    }

    // 5. Full reload + second client live SSE sync (framed ?frame=1 sessions)
    {
      const ctx1 = await newCtx(browser), ctx2 = await newCtx(browser);
      const t1 = await openShell(ctx1, base, 'livesession');
      await clearDaemonState(t1.page);
      const t2 = await openShell(ctx2, base, 'livesession');

      await plusDot(t1.page).click();
      await t1.page.locator('#bgal .gal-plus .gl-target-btn[data-target="global"]').click();
      await t1.page.locator('#bgal .gal-plus [data-launch="scratchpad"]').click();
      await waitCount(gDot(t1.page), 1, 't1 global scratchpad created');
      const id = await gDot(t1.page).first().getAttribute('data-global');
      await gPage(t1.page, id).locator('input.sp-title').fill('Synced Note');
      await gPage(t1.page, id).locator('textarea.sp-body').fill('live sse payload');
      await gPage(t1.page, id).locator('textarea.sp-body').blur();

      await plusDot(t1.page).click();
      await t1.page.locator('#bgal .gal-plus [data-preset-add]').click();
      await t1.page.locator('#bgal .gal-plus .gl-preset-label').fill('SSE Preset');
      await t1.page.locator('#bgal .gal-plus .gl-preset-val').fill(webBase + '/app');
      await t1.page.locator('#bgal .gal-plus [data-preset-save]').click();

      // Tab 2 receives panel + edited body + preset live via SSE.
      await waitCount(gDot(t2.page, id), 1, 't2 panel via SSE');
      await gDot(t2.page, id).click();
      await until(async () => (await gPage(t2.page, id).locator('textarea.sp-body').inputValue()) === 'live sse payload', 't2 body via SSE');
      await plusDot(t2.page).click();
      await waitCount(t2.page.locator('#bgal .gal-plus .gl-preset-row .gl-preset-name', { hasText: 'SSE Preset' }), 1, 't2 preset via SSE');

      // Full reload Tab 1 restores persisted state.
      const f1 = await reloadShell(t1.tab);
      await waitCount(gDot(f1, id), 1, 't1 restored after reload');
      await gDot(f1, id).click();
      assert.equal(await gPage(f1, id).locator('textarea.sp-body').inputValue(), 'live sse payload');
      await plusDot(f1).click();
      assert.equal(await f1.locator('#bgal .gal-plus .gl-preset-row .gl-preset-name', { hasText: 'SSE Preset' }).count(), 1);
      assert.deepEqual(t1.errors, [], 'scenario 5 t1 zero errors');
      assert.deepEqual(t2.errors, [], 'scenario 5 t2 zero errors');
      passed.push('5. Full reload persistence + concurrent framed-tab live SSE sync');
      await ctx1.close();
      await ctx2.close();
    }

    // 6. Drag-to-pin onto Session + and Global section + strict session-only rejection
    {
      const ctx = await newCtx(browser);
      await routeTerminal(ctx);
      await ctx.route('**/fs/outside', r => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ kind: 'text', name: 'outside.txt', text: 'outside preview content', size: 23 }) }));
      const { tab, page, errors } = await openShell(ctx, base, 'livesession');
      await clearDaemonState(page);

      const dragFlags = () => page.evaluate(() => ({
        ok: document.getElementById('bgal').classList.contains('gal-drag-global-ok'),
        drop: document.querySelector('#bgal .gal-group-global').classList.contains('drop')
      }));

      // 6a: Eligible scratchpad onto empty Global drop slot -> Symmetric Move.
      await pinScratchpad(page, 'Drag Memo', 'dragged to global');
      await waitCount(sDots(page), 1, 'session scratchpad pinned');
      await sDots(page).first().click();
      const emptyDrop = page.locator('#bgal .gal-group-global .gal-global-drop-empty[data-global-drop="1"]');
      await emptyDrop.waitFor({ state: 'visible' });
      const okFlags = await dragMouse(tab, await gripInTab(page.locator('#bgal .gal-page[data-active] .bcard[data-kind="scratchpad"] .bc-hd')), await centerInTab(emptyDrop), dragFlags);
      assert.deepEqual(okFlags, { ok: true, drop: true }, '6a scratchpad enables global drop');
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]'), 1, '6a scratchpad promoted');
      assert.equal(await sDots(page).count(), 0, '6a original session card removed');

      // Eligible explorer -> Global explorer.
      await page.evaluate(() => { const c = window.WsFiles.open({}); c.pin(true); });
      await waitCount(sDots(page), 1, 'session explorer pinned');
      await sDots(page).first().click();
      await dragMouse(tab, await gripInTab(page.locator('#bgal .gal-page[data-active] .bcard[data-kind="explorer"] .bc-hd')), await centerInTab(page.locator('#bgal .gal-group-global')));
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="explorer"]'), 1, '6a explorer promoted');

      // Eligible {url} web -> Global web.
      await page.evaluate(u => { const c = window.WsWeb.open({ url: u }); c.pin(true); }, webBase + '/app');
      await waitCount(sDots(page), 1, 'session url web pinned');
      await sDots(page).first().click();
      await dragMouse(tab, await gripInTab(page.locator('#bgal .gal-page[data-active] .bcard[data-kind="web"] .bc-hd')), await centerInTab(page.locator('#bgal .gal-group-global')));
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="web"]'), 1, '6a url web promoted');

      // Topic onto Session + -> Session page, NOT Global.
      const gBefore = await gDot(page).count();
      await dragMouse(tab, await gripInTab(page.locator('#r-board section.topic[data-topic="alpha"] > .tophead > .tbar')), await centerInTab(plusDot(page)));
      await waitCount(sDots(page), 1, '6a topic docked onto Session +');
      assert.equal(await gDot(page).count(), gBefore, '6a Session + drag did not add to Global');

      // 6b: Strict rejection of 4 session-only units over .gal-group-global.
      const checkReject = async (label, head) => {
        const flags = await dragMouse(tab, await gripInTab(head), await centerInTab(page.locator('#bgal .gal-group-global')), dragFlags);
        assert.deepEqual(flags, { ok: false, drop: false }, `6b ${label} rejected`);
        assert.equal(await gDot(page).count(), gBefore, `6b ${label} never added to Global`);
      };
      await checkReject('whiteboard topic', page.locator('#r-board section.topic[data-topic="beta"] > .tophead > .tbar'));

      await plusDot(page).click();
      await page.locator('#bgal .gal-plus .gl-target-btn[data-target="session"]').click();
      await page.locator('#bgal .gal-plus [data-launch="term"]').click();
      await waitCount(page.locator('#bgal .gal-page[data-active] .bcard[data-kind="terminal"]'), 1, '6b terminal opened');
      await checkReject('session terminal', page.locator('#bgal .gal-page[data-active] .bcard[data-kind="terminal"] .bc-hd'));

      await page.evaluate(() => { const c = window.WsWeb.open({ path: 'static-page.html' }); c.pin(true); c.show(); });
      await waitCount(page.locator('#bgal .gal-page[data-active] .bcard[data-kind="web"]'), 1, '6b static web opened');
      await checkReject('static {path} web', page.locator('#bgal .gal-page[data-active] .bcard[data-kind="web"] .bc-hd'));

      await page.evaluate(() => { const c = window.WsCards.open('preview', { path: 'outside.txt', out: true }); c.pin(true); c.show(); });
      await waitCount(page.locator('#bgal .gal-page[data-active] .bcard[data-kind="preview"]'), 1, '6b outside preview opened');
      await checkReject('outside-link (data.out) preview', page.locator('#bgal .gal-page[data-active] .bcard[data-kind="preview"] .bc-hd'));

      assert.deepEqual(errors, [], 'scenario 6 zero errors');
      passed.push('6. Drag-to-pin onto Session + and Global (incl. empty slot) + strict rejection of 4 session-only units');
      await ctx.close();
    }

    // 7. Symmetric Move .lmenu Promote & Demote (2279) with Tab 2 SSE verification
    {
      const ctx1 = await newCtx(browser), ctx2 = await newCtx(browser);
      const t1 = await openShell(ctx1, base, 'livesession');
      await clearDaemonState(t1.page);
      const t2 = await openShell(ctx2, base, 'livesession');

      await pinScratchpad(t1.page, 'Promote Me', 'roundtrip content', true);
      await waitCount(sDots(t1.page), 1, '7 session scratchpad pinned');

      await t1.page.locator('#bgal .gal-page[data-active] .bcard[data-kind="scratchpad"] button.bc-menu').click();
      await t1.page.locator('.lmenu.gal-card-menu [data-act="promote"]').click();
      await waitCount(t1.page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]'), 1, '7 promoted in Tab 1');
      assert.equal(await sDots(t1.page).count(), 0, '7 Session card removed after Promote');
      const pid = await t1.page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]').first().getAttribute('data-global');
      await waitCount(gDot(t2.page, pid), 1, '7 promoted synced to Tab 2 via SSE');

      await gPage(t1.page, pid).locator('button.bc-menu').click();
      await t1.page.locator('.lmenu.gal-card-menu [data-act="demote"]').click();
      await waitCount(gDot(t1.page), 0, '7 global deleted in Tab 1');
      await waitCount(gDot(t2.page), 0, '7 global deleted in Tab 2 via SSE');
      await waitCount(sDots(t1.page), 1, '7 demoted card docked in Tab 1');
      assert.equal(await t1.page.locator('#bgal .gal-page[data-active] textarea.sp-body').inputValue(), 'roundtrip content', '7 demoted kept content');
      const added = await apiPost(t1.page, { action: 'add', kind: 'scratchpad', title: 'Close via dot', data: { text: 'global close sentinel' } });
      assert.equal(added.status, 200);
      const closeId = added.body.panel.id;
      await waitCount(gDot(t2.page, closeId), 1, 'global close sentinel reaches second tab');
      const dot = gDot(t1.page, closeId);
      const close = t1.page.locator(`#bgal .gal-dot-wrap:has(.gal-dot[data-global="${closeId}"]) .gal-dot-close`);
      await dot.focus();
      await until(() => close.evaluate(el => +getComputedStyle(el).opacity === 1), 'global focus exposes x');
      await dot.hover();
      await close.click();
      await waitCount(gDot(t1.page, closeId), 0, 'global dot x removes panel locally');
      await waitCount(gDot(t2.page, closeId), 0, 'global dot x removal reaches second tab');
      assert.equal((await apiGet(t1.page)).body.panels.some(p => p.id === closeId), false);
      assert.deepEqual(t1.errors, [], 'scenario 7 t1 zero errors');
      assert.deepEqual(t2.errors, [], 'scenario 7 t2 zero errors');
      passed.push('7. Symmetric Move .lmenu Promote & Demote synced across concurrent tabs');
      await ctx1.close();
      await ctx2.close();
    }

    await runSafetyScenarios({
      browser, base, projectDir, newCtx, openShell, reloadShell, swapToSession,
      clearDaemonState, apiGet, apiPost, pinScratchpad, until, waitCount,
      gDot, gPage, sDots, STORE_PREFIX, passed
    });

    // 8 & 9. .gal-plus launcher extensions, presets, screenshots & < 1100px narrow
    {
      const ctx = await newCtx(browser, 1440, 900);
      await routeTerminal(ctx);
      const { tab, page, errors } = await openShell(ctx, base, 'livesession');
      await clearDaemonState(page);

      await pinScratchpad(page, 'Session Note', 'pinned in session');
      await waitCount(sDots(page), 1, '8 session dot ready');

      await plusDot(page).click();
      await page.locator('#bgal .gal-plus[data-active]').waitFor({ state: 'attached' });
      for (const k of ['term', 'files', 'web', 'scratchpad']) {
        assert.equal(await page.locator(`#bgal .gal-plus [data-launch="${k}"]`).isVisible(), true, `8 session shows ${k}`);
      }

      // Global target hides term; web rejects {path}.
      await page.locator('#bgal .gal-plus .gl-target-btn[data-target="global"]').click();
      assert.equal(await page.locator('#bgal .gal-plus [data-launch="term"]').isVisible(), false, '8 global hides term');
      await page.locator('#bgal .gal-plus [data-launch="web"]').click();
      await page.locator('#gal-launch-form input.gl-in').fill('static-page.html');
      await page.locator('#gal-launch-form button.gl-go').click();
      await page.locator('#bgal .gal-plus .gl-err').first().waitFor({ state: 'visible', timeout: 3000 });
      await page.locator('#gal-launch-form input.gl-in').press('Escape');

      // Launch & edit Global scratchpad.
      await page.locator('#bgal .gal-plus [data-launch="scratchpad"]').click();
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]'), 1, '8 global scratchpad created');
      const noteId = await page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]').first().getAttribute('data-global');
      await gPage(page, noteId).locator('input.sp-title').fill('Launch Memo');
      await gPage(page, noteId).locator('textarea.sp-body').fill('persisted scratchpad line');
      await gPage(page, noteId).locator('textarea.sp-body').blur();
      await until(async () => {
        const p = (await apiGet(page)).body.panels.find(x => x.id === noteId);
        return p && p.title === 'Launch Memo' && p.data && p.data.text === 'persisted scratchpad line';
      }, '8 scratchpad persisted');

      // Save url, file, folder presets.
      await plusDot(page).click();
      const savePreset = async (kind, label, value) => {
        await page.locator('#bgal .gal-plus [data-preset-add]').click();
        await page.locator(`#bgal .gal-plus .gl-preset-kind[data-preset-kind="${kind}"]`).click();
        await page.locator('#bgal .gal-plus .gl-preset-label').fill(label);
        await page.locator('#bgal .gal-plus .gl-preset-val').fill(value);
        await page.locator('#bgal .gal-plus [data-preset-save]').click();
        await waitCount(page.locator('#bgal .gal-plus .gl-preset-row .gl-preset-name', { hasText: label }), 1, `8 saved ${kind} preset`);
      };
      await savePreset('url', 'Dev App', webBase + '/app');
      await savePreset('file', 'Hello File', path.join(projectDir, 'hello.txt'));
      await savePreset('folder', 'Subdir', path.join(projectDir, 'subdir'));
      await capture(tab, 'wide-rail-and-launcher.png');

      // Launch each preset on Global.
      await page.locator('#bgal .gal-plus .gl-preset-row[data-preset-kind="url"] .gl-preset-btn').click();
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="web"]'), 1, '8 url preset -> global web');
      const wId = await page.locator('#bgal .gal-dot.global[data-kind="web"]').first().getAttribute('data-global');
      await until(() => gPage(page, wId).locator('iframe').count().then(n => n >= 1), '8 url preset iframe mounted');

      await plusDot(page).click();
      await page.locator('#bgal .gal-plus .gl-target-btn[data-target="global"]').click();
      await page.locator('#bgal .gal-plus .gl-preset-row[data-preset-kind="file"] .gl-preset-btn').click();
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="preview"]'), 1, '8 file preset -> global preview');
      const pvId = await page.locator('#bgal .gal-dot.global[data-kind="preview"]').first().getAttribute('data-global');
      await until(async () => (await gPage(page, pvId).locator('.pv-txt').textContent().catch(() => '')).includes('Global panel preview hello sentinel'), '8 file preset rendered');

      await plusDot(page).click();
      await page.locator('#bgal .gal-plus .gl-target-btn[data-target="global"]').click();
      await page.locator('#bgal .gal-plus .gl-preset-row[data-preset-kind="folder"] .gl-preset-btn').click();
      await waitCount(page.locator('#bgal .gal-dot.global[data-kind="explorer"]'), 1, '8 folder preset -> global explorer');
      const dirId = await page.locator('#bgal .gal-dot.global[data-kind="explorer"]').first().getAttribute('data-global');
      await gPage(page, dirId).locator('.fentry[data-entry="nested.txt"]').waitFor({ state: 'visible', timeout: 10000 });
      await capture(tab, 'wide-global-panel.png');

      // Remove folder preset & verify persistence across reload.
      await plusDot(page).click();
      await page.locator('#bgal .gal-plus .gl-preset-row[data-preset-kind="folder"] [data-preset-remove]').click();
      await waitCount(page.locator('#bgal .gal-plus .gl-preset-row[data-preset-kind="folder"]'), 0, '8 folder preset removed');
      const fr = await reloadShell(tab);
      await waitCount(gDot(fr), 4, '8 4 global panels restored');
      await gDot(fr, noteId).click();
      assert.equal(await gPage(fr, noteId).locator('textarea.sp-body').inputValue(), 'persisted scratchpad line');
      await plusDot(fr).click();
      assert.equal(await fr.locator('#bgal .gal-plus .gl-preset-row[data-preset-kind="folder"]').count(), 0, '8 removed preset stays gone');
      assert.equal(await fr.locator('#bgal .gal-plus .gl-preset-row').count(), 2, '8 remaining 2 presets restored');
      passed.push('8. .gal-plus launcher extensions (target switch, scratchpad, url/file/folder presets + remove)');

      // 9. < 1100px narrow-mode transitions
      await tab.setViewportSize({ width: 960, height: 800 });
      const boardTab = fr.locator('#conv-right-group [data-cv-right="board"]');
      await boardTab.waitFor({ state: 'visible', timeout: 5000 });
      await boardTab.click();
      // One column hides the rail: the strip's right group mirrors its dots.
      await until(() => fr.evaluate(() => getComputedStyle(document.querySelector('#bgal > .gal-rail')).display === 'none' && !document.getElementById('bgal').hidden), '9 one column hides the rail');
      const readNarrowGeom = () => fr.evaluate(() => {
        const group = document.getElementById('conv-right-group'), rail = group.getBoundingClientRect();
        const dots = [...group.querySelectorAll('.gal-dot')];
        const gDots = [...group.querySelectorAll('.gal-dot.global')];
        return {
          homeFirst: !!(dots[0] && dots[0].getAttribute('data-cv-right') === 'board'),
          globalCount: gDots.length,
          allVisible: gDots.every(d => {
            const r = d.getBoundingClientRect();
            return r.width > 0 && r.height > 0 && r.left >= 0 && r.right <= innerWidth && r.top >= 0 && r.bottom <= innerHeight && r.left >= rail.left - 1 && r.right <= rail.right + 1;
          })
        };
      });
      await until(async () => {
        const g = await readNarrowGeom();
        return g.homeFirst && g.globalCount === 4 && g.allVisible;
      }, '9 Home first & all Global dots visible');
      assert.deepEqual(await readNarrowGeom(), { homeFirst: true, globalCount: 4, allVisible: true }, '9 Home first & all Global dots visible');

      const mGlobal = id => mirror(fr, `.gal-dot.global[data-global="${id}"]`), mHome = mirror(fr, '[data-cv-right="board"]');
      await mGlobal(noteId).click();
      await waitCount(fr.locator(`.gal-global-page[data-global="${noteId}"][data-active]`), 1, '9 click global dot in narrow');
      await capture(tab, 'narrow-rail.png');

      await mHome.click();
      await waitPos(fr, -1, '9 narrow Home (-1)');
      await mirror(fr, '.gal-dot.page').first().click();
      await waitPos(fr, 0, '9 narrow Session (0)');
      await mGlobal(pvId).click();
      await waitCount(fr.locator(`.gal-global-page[data-global="${pvId}"][data-active]`), 1, '9 narrow Global preview');
      await mirror(fr, '.gal-dot.sys[data-sys="ticketmap"]').click();
      await waitCount(fr.locator('#bgal .gal-sys-page.gal-sys-tmpage[data-active]'), 1, '9 narrow System ticketmap');
      await mGlobal(noteId).click();
      await waitCount(fr.locator(`.gal-global-page[data-global="${noteId}"][data-active]`), 1, '9 narrow back to Global');
      await mHome.click();
      await waitPos(fr, -1, '9 narrow back to Home');
      // The Conversation launcher can create a Global panel in one column.
      // Its selected dot and rendered page must become visible together.
      const beforeGlobalIds = (await apiGet(fr)).body.panels.map(p => p.id);
      await fr.locator('#conv-tab-add').click();
      await fr.locator('#conv-plus').waitFor({ state: 'visible' });
      await fr.locator('#conv-plus [data-target="global"]').click();
      await fr.locator('#conv-plus [data-launch="scratchpad"]').click();
      await until(async () => (await apiGet(fr)).body.panels.length === beforeGlobalIds.length + 1, 'narrow Conversation + Global Memo created');
      const createdGlobal = (await apiGet(fr)).body.panels.find(p => !beforeGlobalIds.includes(p.id));
      await until(() => fr.locator('#grid').getAttribute('data-tab').then(v => v === 'board'), 'Global launch reveals board side');
      await gPage(fr, createdGlobal.id).waitFor({ state: 'visible' });
      assert.equal(await mGlobal(createdGlobal.id).getAttribute('aria-selected'), 'true');
      assert.deepEqual(errors, [], 'scenario 8+9 zero errors');
      passed.push('9. < 1100px narrow-mode transitions (Home/Session/Global/System, directly clickable dots)');
      await ctx.close();
    }

    for (const line of passed) console.log('ok - ' + line);
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exitCode = 1; });
