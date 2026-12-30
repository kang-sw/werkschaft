// Safety & regression scenarios for global pinned gallery panels:
// - F5: Symmetric Move failure paths (Promote persist-before-close on pending/rejected add;
//       Demote rollback on rejected remove for both newly created and reused Session cards)
// - F1: Promoting a navigated Session explorer preserves live card.explorer.location()
// - F2: Warm session swap during in-flight Promote removes originating persisted Session card
// - F3: Stale initial GET snapshot does not overwrite newer live SSE global-panel state
const assert = require('node:assert/strict');
const path = require('node:path');
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');

function deferred() {
  let resolve;
  const promise = new Promise(r => { resolve = r; });
  return { promise, resolve };
}

async function runSafetyScenarios(env) {
  const {
    browser, base, projectDir, newCtx, openShell, reloadShell, swapToSession,
    clearDaemonState, apiGet, apiPost, pinScratchpad, until, waitCount,
    gDot, gPage, sDots, STORE_PREFIX, passed
  } = env;

  const allowInjected500 = errs => errs.filter(e => !/status of 500/.test(e));

  // S1–S3 (F5): Symmetric Move failure-safety paths
  {
    const ctx = await newCtx(browser);
    let mode = 'pass';
    let addGate = null, addSeen = null;
    let remGate = null, remSeen = null;
    await ctx.route('**/api/gallery/global-panels', async route => {
      const req = route.request();
      if (req.method() !== 'POST') return route.continue();
      const body = JSON.parse(req.postData() || '{}');
      if (mode === 'fail-add' && body.action === 'add') {
        if (addSeen) addSeen.resolve();
        if (addGate) await addGate.promise;
        return route.fulfill({
          status: 500, contentType: 'application/json',
          body: JSON.stringify({ ok: false, error: 'injected promote failure' })
        });
      }
      if (mode === 'fail-remove' && body.action === 'remove') {
        if (remSeen) remSeen.resolve();
        if (remGate) await remGate.promise;
        return route.fulfill({
          status: 500, contentType: 'application/json',
          body: JSON.stringify({ ok: false, error: 'injected remove failure' })
        });
      }
      return route.continue();
    });

    const { page, errors } = await openShell(ctx, base, 'livesession');
    await clearDaemonState(page);

    // S1 (F5a): Promote persist-before-close while POST add is pending and when it fails.
    await pinScratchpad(page, 'Keep On Fail', 'survives failed promote', true);
    await waitCount(sDots(page), 1, 'S1 session scratchpad pinned');
    mode = 'fail-add';
    addGate = deferred(); addSeen = deferred();
    await page.locator('#bgal .gal-page[data-active] .bcard[data-kind="scratchpad"] button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="promote"]').click();
    await addSeen.promise;

    // While POST add is still in flight, originating Session card must remain open and docked.
    assert.equal(await sDots(page).count(), 1, 'S1 source card kept while add pending');
    assert.equal(await gDot(page).count(), 0, 'S1 no global dot while add pending');
    assert.equal(await page.locator('#bgal .gal-page[data-active] textarea.sp-body').inputValue(), 'survives failed promote');

    // Reject POST add with 500 -> source Session card remains intact; no Global panel created.
    addGate.resolve();
    await until(() => page.evaluate(() => window.WsCards.list('scratchpad').every(c => !c._promoting)), 'S1 promote settled after failure');
    assert.equal(await sDots(page).count(), 1, 'S1 source card kept after add failure');
    assert.equal(await page.evaluate(() => window.WsCards.list('scratchpad').length), 1, 'S1 source card still registered');
    assert.equal(await page.locator('#bgal .gal-page[data-active] textarea.sp-body').inputValue(), 'survives failed promote');
    assert.equal(await gDot(page).count(), 0, 'S1 no global dot after add failure');
    assert.equal((await apiGet(page)).body.panels.length, 0, 'S1 daemon still has 0 panels');

    // Retry Promote with passthrough -> succeeds cleanly.
    mode = 'pass';
    await page.locator('#bgal .gal-page[data-active] .bcard[data-kind="scratchpad"] button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="promote"]').click();
    await waitCount(gDot(page), 1, 'S1 retry promote succeeded');
    assert.equal(await sDots(page).count(), 0, 'S1 source card closed after retry promote');
    const spPid = await gDot(page).first().getAttribute('data-global');

    // S2 (F5b): Demote rollback when remove fails (newly created Session card must be closed).
    mode = 'fail-remove';
    remGate = deferred(); remSeen = deferred();
    await gDot(page, spPid).click();
    await gPage(page, spPid).locator('button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="demote"]').click();
    await remSeen.promise;

    // Newly created Session card is open & pinned while remove is in flight.
    await waitCount(sDots(page), 1, 'S2 new session card created while remove pending');
    assert.equal(await page.evaluate(() => window.WsCards.list('scratchpad').length), 1);

    // Reject POST remove -> newly created Session card closed; Global panel remains intact.
    remGate.resolve();
    await waitCount(sDots(page), 0, 'S2 new session card rolled back on remove failure');
    assert.equal(await page.evaluate(() => window.WsCards.list('scratchpad').length), 0, 'S2 no duplicate session scratchpad left');
    assert.equal(await gDot(page, spPid).count(), 1, 'S2 global panel retained on remove failure');
    assert.equal((await apiGet(page)).body.panels.some(p => p.id === spPid), true, 'S2 daemon retains global panel');

    // S3 (F5c): Demote rollback when remove fails on an EXISTING reused Session preview card.
    mode = 'pass';
    await clearDaemonState(page);
    await waitCount(gDot(page), 0, 'S3 cleared before preview test');
    const pvResp = await apiPost(page, { action: 'add', kind: 'preview', title: 'hello.txt', data: { root: projectDir, path: 'hello.txt' } });
    assert.equal(pvResp.status, 200);
    const pvId = pvResp.body.panel.id;
    await waitCount(gDot(page, pvId), 1, 'S3 global preview mounted');

    // Open an unpinned Session preview card for the same {root, path}.
    const existingId = await page.evaluate(root => {
      const c = window.WsPreview.open('hello.txt', { keep: true, root });
      return c ? c.id : '';
    }, projectDir);
    assert.ok(existingId, 'S3 existing unpinned preview card opened');
    assert.equal(await sDots(page).count(), 0, 'S3 existing preview starts unpinned');

    // Trigger Demote while remove is held & rejected -> card is temporarily pinned, then unpinned (NOT closed).
    mode = 'fail-remove';
    remGate = deferred(); remSeen = deferred();
    await gDot(page, pvId).click();
    await gPage(page, pvId).locator('button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="demote"]').click();
    await remSeen.promise;

    await waitCount(sDots(page), 1, 'S3 reused preview pinned while remove pending');
    assert.equal(await page.evaluate(() => window.WsCards.list('preview').length), 1, 'S3 reused existing card instead of duplicating');

    remGate.resolve();
    await waitCount(sDots(page), 0, 'S3 reused preview restored to unpinned on remove failure');
    const afterUnpin = await page.evaluate(() => window.WsCards.list('preview').map(c => ({ id: c.id, pinned: !!c.pinned })));
    assert.deepEqual(afterUnpin, [{ id: existingId, pinned: false }], 'S3 existing card kept open with unpinned state restored');
    assert.equal(await gDot(page, pvId).count(), 1, 'S3 global preview retained');

    // Also verify already-pinned reused card stays pinned when remove fails.
    await page.evaluate(id => {
      const box = document.getElementById('wstoasts');
      if (box) box.textContent = '';
      const c = window.WsCards.list('preview').find(x => x.id === id);
      if (c) c.pin(true);
    }, existingId);
    await waitCount(sDots(page), 1, 'S3 existing preview now pinned');
    remGate = deferred(); remSeen = deferred();
    await gDot(page, pvId).click();
    await gPage(page, pvId).locator('button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="demote"]').click();
    await remSeen.promise;
    remGate.resolve();
    await page.locator('#wstoasts .wstoast.warn', { hasText: 'injected remove failure' }).first().waitFor({ state: 'visible', timeout: 5000 });
    const afterPinned = await page.evaluate(() => window.WsCards.list('preview').map(c => ({ id: c.id, pinned: !!c.pinned })));
    assert.deepEqual(afterPinned, [{ id: existingId, pinned: true }], 'S3 already-pinned reused card stays pinned on remove failure');
    assert.equal(await gDot(page, pvId).count(), 1, 'S3 global preview still retained');

    assert.deepEqual(allowInjected500(errors), [], 'S1-S3 zero unexpected errors');
    passed.push('S1-S3 (F5). Symmetric Move failure safety: Promote persist-before-close + Demote rollback (new & reused card pin restore)');
    await ctx.close();
  }

  // S4 (F1): Promoting a navigated Session explorer pins its live navigated folder
  {
    const ctx = await newCtx(browser);
    const { tab, page, errors } = await openShell(ctx, base, 'livesession');
    await clearDaemonState(page);

    await page.evaluate(() => {
      const c = window.WsFiles.open({});
      c.pin(true);
      c.show();
    });
    await waitCount(sDots(page), 1, 'S4 session explorer pinned');
    const expCard = page.locator('#bgal .gal-page[data-active] .bcard[data-kind="explorer"]');
    const subEntry = expCard.locator('.fentry[data-entry="subdir"]');
    await subEntry.waitFor({ state: 'visible', timeout: 10000 });
    await subEntry.dblclick();
    await expCard.locator('.fentry[data-entry="subdir/nested.txt"]').waitFor({ state: 'visible', timeout: 10000 });
    assert.equal(await page.evaluate(() => window.WsCards.list('explorer')[0].explorer.location().dir), 'subdir', 'S4 explorer navigated to subdir');

    await expCard.locator('button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="promote"]').click();
    await waitCount(page.locator('#bgal .gal-dot.global[data-kind="explorer"]'), 1, 'S4 explorer promoted');
    assert.equal(await sDots(page).count(), 0, 'S4 session explorer closed');

    const gpId = await page.locator('#bgal .gal-dot.global[data-kind="explorer"]').first().getAttribute('data-global');
    const panel = (await apiGet(page)).body.panels.find(p => p.id === gpId);
    assert.ok(panel, 'S4 global explorer panel persisted');
    assert.equal(panel.data.root, projectDir.split(path.sep).join('/'), 'S4 promoted root matches projectDir');
    assert.equal(panel.data.dir, 'subdir', 'S4 promoted dir preserves live navigated subdir');
    await gPage(page, gpId).locator('.fentry[data-entry="subdir/nested.txt"]').waitFor({ state: 'visible', timeout: 10000 });

    const fr = await reloadShell(tab);
    await waitCount(gDot(fr, gpId), 1, 'S4 global explorer restored on reload');
    await gDot(fr, gpId).click();
    await gPage(fr, gpId).locator('.fentry[data-entry="subdir/nested.txt"]').waitFor({ state: 'visible', timeout: 10000 });

    assert.deepEqual(errors, [], 'S4 zero errors');
    passed.push('S4 (F1). Promoting a navigated Session explorer preserves live explorer.location()');
    await ctx.close();
  }

  // S5 (F2): Warm session swap while Promote POST is in flight cleans up outgoing Session storage
  {
    const ctx = await newCtx(browser);
    let holdAdd = false, addSeen = deferred(), addRelease = deferred();
    await ctx.route('**/api/gallery/global-panels', async route => {
      const req = route.request();
      if (holdAdd && req.method() === 'POST') {
        const body = JSON.parse(req.postData() || '{}');
        if (body.action === 'add') {
          holdAdd = false;
          addSeen.resolve();
          await addRelease.promise;
          return route.continue();
        }
      }
      return route.continue();
    });

    const { tab, page, errors } = await openShell(ctx, base, 'livesession');
    await clearDaemonState(page);
    await pinScratchpad(page, 'Swap Move', 'move across warm swap', true);
    await waitCount(sDots(page), 1, 'S5 session scratchpad pinned');
    const srcCardId = await page.evaluate(() => window.WsCards.list('scratchpad')[0].id);
    assert.ok(srcCardId, 'S5 captured outgoing card id');

    holdAdd = true;
    await page.locator('#bgal .gal-page[data-active] .bcard[data-kind="scratchpad"] button.bc-menu').click();
    await page.locator('.lmenu.gal-card-menu [data-act="promote"]').click();
    await addSeen.promise;

    // Warm swap away to livepeer while POST add is still pending.
    await swapToSession(tab, page, 'livepeer');

    // Release POST add -> daemon persists Global panel and browser cleans up outgoing livesession record.
    addRelease.resolve();
    await waitCount(page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]'), 1, 'S5 global panel appeared in livepeer');
    await until(async () => page.evaluate(({ k, id }) => {
      const raw = localStorage.getItem(k);
      if (!raw) return true;
      const rec = JSON.parse(raw);
      return !(Array.isArray(rec.cards) && rec.cards.some(c => c && c.id === id));
    }, { k: STORE_PREFIX + 'livesession', id: srcCardId }), 'S5 outgoing session storage cleaned up');

    // Warm swap back to livesession -> no duplicate Session card restored alongside Global panel.
    await swapToSession(tab, page, 'livesession');
    assert.equal(await sDots(page).count(), 0, 'S5 livesession has 0 session dots on return');
    assert.equal(await page.evaluate(() => window.WsCards.list('scratchpad').length), 0, 'S5 no duplicate session scratchpad on return');
    const gpId = await page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]').first().getAttribute('data-global');
    await gDot(page, gpId).click();
    assert.equal(await gPage(page, gpId).locator('textarea.sp-body').inputValue(), 'move across warm swap');

    // Also cover swap-away-and-back while POST add is still in flight (rehydrated live card + re-entry guard).
    await clearDaemonState(page);
    await waitCount(gDot(page), 0, 'S5b cleared global panels');
    await pinScratchpad(page, 'Swap Roundtrip', 'roundtrip while pending', true);
    await waitCount(sDots(page), 1, 'S5b session scratchpad pinned');
    const menuButton = page.locator('#bgal .gal-page[data-active] .bcard[data-kind="scratchpad"] button.bc-menu');
    const promote = page.locator('.lmenu.gal-card-menu [data-act="promote"]');
    // Deliver the late board scroll even when restoration finished before the click.
    await menuButton.click();
    await page.locator('#bcol').dispatchEvent('scroll', { bubbles: false });
    assert.equal(await promote.isVisible(), true, 'S5b board scroll leaves Gallery Promote open');
    await page.locator('#bgal .gal-page[data-active]').dispatchEvent('scroll', { bubbles: false });
    assert.equal(await promote.count(), 0, 'S5b scrolling the active Gallery page dismisses the menu');

    addSeen = deferred(); addRelease = deferred();
    holdAdd = true;
    await menuButton.click();
    await promote.click();
    await addSeen.promise;
    await swapToSession(tab, page, 'livepeer');
    await swapToSession(tab, page, 'livesession');
    await waitCount(sDots(page), 1, 'S5b rehydrated session scratchpad still docked while pending');
    // Second Promote click on rehydrated card must be ignored while first POST is in flight.
    await sDots(page).first().click();
    await menuButton.click();
    await promote.click();
    addRelease.resolve();
    await waitCount(page.locator('#bgal .gal-dot.global[data-kind="scratchpad"]'), 1, 'S5b exactly one global panel created');
    await waitCount(sDots(page), 0, 'S5b rehydrated session card closed when POST resolved');
    assert.equal(await page.evaluate(() => window.WsCards.list('scratchpad').length), 0, 'S5b zero session scratchpads remain');
    assert.equal((await apiGet(page)).body.panels.length, 1, 'S5b re-entry guard prevented duplicate daemon add');

    assert.deepEqual(errors, [], 'S5 zero errors');
    passed.push('S5 (F2). Warm session swap during in-flight Promote completes Symmetric Move without Copy');
    await ctx.close();
  }

  // S6 (F3): Delayed initial GET (rev N) must not overwrite newer live SSE state (rev N+1)
  {
    const prepCtx = await newCtx(browser);
    const prep = await openShell(prepCtx, base, 'livesession');
    await clearDaemonState(prep.page);
    const p1 = (await apiPost(prep.page, { action: 'add', kind: 'scratchpad', title: 'Rev1 Panel', data: { text: 'rev1 body' } })).body.panel;
    assert.ok(p1 && p1.id, 'S6 seeded rev1 panel');

    const ctx1 = await newCtx(browser);
    let intercepted = false;
    const getHeld = deferred(), getRelease = deferred(), streamReady = deferred();
    ctx1.on('page', p => p.on('websocket', ws => {
      if (ws.url().includes('/s/livesession/events')) {
        ws.once('framereceived', () => streamReady.resolve());
      }
    }));
    await ctx1.route('**/api/gallery/global-panels', async route => {
      if (!intercepted && route.request().method() === 'GET') {
        intercepted = true;
        const resp = await route.fetch();
        const body = await resp.text();
        getHeld.resolve();
        await getRelease.promise;
        return route.fulfill({ response: resp, body });
      }
      return route.continue();
    });

    const t1 = await openShell(ctx1, base, 'livesession');
    await getHeld.promise;
    await streamReady.promise;

    const p2 = (await apiPost(prep.page, { action: 'add', kind: 'scratchpad', title: 'Rev2 Panel', data: { text: 'newer sse body' } })).body.panel;
    assert.ok(p2 && p2.id, 'S6 added rev2 panel');
    await waitCount(gDot(t1.page), 2, 'S6 Tab 1 received rev2 panel via live SSE while initial GET held');

    // Now release the stale rev1 initial GET response.
    getRelease.resolve();
    await until(() => t1.page.evaluate(() =>
      performance.getEntriesByType('resource').some(e => e.name.includes('/api/gallery/global-panels') && e.responseEnd > 0)
    ), 'S6 delayed initial GET completed');
    await t1.page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

    // Tab 1 must retain BOTH rev1 and rev2 panels and must not have rolled back.
    assert.equal(await gDot(t1.page).count(), 2, 'S6 stale initial GET did not roll back rev2 SSE state');
    assert.equal(await gDot(t1.page, p2.id).count(), 1, 'S6 rev2 panel still present');
    await gDot(t1.page, p2.id).click();
    assert.equal(await gPage(t1.page, p2.id).locator('textarea.sp-body').inputValue(), 'newer sse body');

    assert.deepEqual(t1.errors, [], 'S6 t1 zero errors');
    assert.deepEqual(prep.errors, [], 'S6 prep zero errors');
    passed.push('S6 (F3). Delayed initial GET (stale rev) does not roll back newer live SSE global-panel state');
    await ctx1.close();
    await prepCtx.close();
  }

  await runWarmGlobalFilesScenario(env);
}

async function runWarmGlobalFilesScenario(env) {
  const {
    browser, base, projectDir, newCtx, openShell, swapToSession,
    clearDaemonState, apiPost, gDot, gPage, passed
  } = env;

  const ctx = await newCtx(browser);
  applyDefaultTimeouts(ctx);
  const { tab, page, errors } = await openShell(ctx, base, 'livesession');
  const fsListReqs = [];
  const fsListResps = [];
  tab.on('request', req => {
    const u = new URL(req.url());
    if (u.pathname === '/s/host0/fs/list') fsListReqs.push(u.pathname + u.search);
  });
  tab.on('response', res => {
    const u = new URL(res.url());
    if (u.pathname === '/s/host0/fs/list') fsListResps.push({ status: res.status(), url: u.pathname + u.search });
  });

  await clearDaemonState(page);
  assert.equal(await page.evaluate(() => document.documentElement.hasAttribute('data-sysopen')), true, 'S7 local viewer required');

  const added = await apiPost(page, {
    action: 'add',
    kind: 'explorer',
    title: 'Warm Files',
    data: { root: projectDir, dir: '' }
  });
  assert.equal(added.status, 200);
  const expId = added.body.panel.id;
  await gDot(page, expId).waitFor({ state: 'attached' });

  await gDot(page, expId).click();
  const expPage = gPage(page, expId);
  await expPage.locator('.fentry[data-entry="hello.txt"]').waitFor({ state: 'visible' });
  await waitUntil('S7 initial /s/host0/fs/list settled', () => ({
    ok: fsListReqs.length >= 1 && fsListResps.length === fsListReqs.length && fsListResps.every(r => r.status === 200),
    detail: JSON.stringify({ reqs: fsListReqs.length, resps: fsListResps.length })
  }));
  await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  assert.equal(await page.evaluate(id => window.WsCards.activeGlobal() === id, expId), true, 'S7 global explorer active on livesession');
  await page.evaluate(id => {
    window.__warmFilesPane = document.querySelector(`.gal-global-page[data-global="${id}"] .fpane`);
  }, expId);
  const countAfterA = fsListReqs.length;

  for (const rid of ['livepeer', 'livesession']) {
    await swapToSession(tab, page, rid);
    await waitUntil('S7 warm swap to ' + rid + ' settled', async () => {
      const state = await page.evaluate(({ id, wantRid }) => {
        const gal = document.getElementById('bgal');
        const pane = document.querySelector(`.gal-global-page[data-global="${id}"][data-active] .fpane`);
        return {
          rid: window.WsSessionState && window.WsSessionState().rid,
          wantRid,
          bound: !!(window.WsCards && window.WsCards.bound()),
          hold: !!(gal && (gal.inert || gal.hasAttribute('data-session-hold'))),
          active: window.WsCards && window.WsCards.activeGlobal(),
          samePane: !!(pane && pane === window.__warmFilesPane),
          hasEntry: !!(pane && pane.querySelector('.fentry[data-entry="hello.txt"]'))
        };
      }, { id: expId, wantRid: rid });
      return {
        ok: state.rid === rid && state.bound && !state.hold && state.active === expId && state.samePane && state.hasEntry,
        detail: JSON.stringify(state)
      };
    });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    assert.equal(fsListReqs.length, countAfterA, `S7 warm swap to ${rid} must not issue /s/host0/fs/list`);
  }

  const refreshBtn = expPage.getByRole('button', { name: 'Refresh' });
  await refreshBtn.waitFor({ state: 'visible' });
  await refreshBtn.click();
  await waitUntil('S7 user Refresh button triggers /s/host0/fs/list', () => ({
    ok: fsListReqs.length === countAfterA + 1 && fsListResps.length === fsListReqs.length && fsListResps.at(-1).status === 200,
    detail: JSON.stringify({ reqs: fsListReqs.length, resps: fsListResps.length })
  }));

  await clearDaemonState(page);
  assert.deepEqual(errors, [], 'S7 zero errors');
  passed.push('S7. Unchanged warm local global Files A/B/A skips /s/host0/fs/list while user Refresh still fetches');
  await ctx.close();
}

module.exports = { runSafetyScenarios };
