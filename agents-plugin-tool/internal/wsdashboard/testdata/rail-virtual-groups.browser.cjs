// Run by TestRailVirtualGroupsBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { applyDefaultTimeouts, waitUntil } = require('../../wstestutil/js/testwait.cjs');
const [base, shots] = process.argv.slice(2);

async function openContext(browser, opts = {}) {
  const ctx = await browser.newContext({
    viewport: { width: 1680, height: 1000 },
    deviceScaleFactor: 1,
    locale: opts.locale || 'en-US',
    colorScheme: opts.theme || 'dark',
    reducedMotion: opts.reducedMotion || 'no-preference',
  });
  await ctx.addCookies([
    { name: 'ws_dashboard_theme', value: opts.theme || 'dark', url: base },
    { name: 'ws_dashboard_lang', value: opts.lang || 'en', url: base },
  ]);
  const page = await ctx.newPage();
  applyDefaultTimeouts(page);
  const errors = [];
  page.on('pageerror', e => errors.push(`pageerror: ${e.message}`));
  page.on('response', r => {
    if (r.status() >= 400 && (r.url().includes('rail-virtual') || r.url().includes('/rail/virtual-groups'))) {
      errors.push(`http ${r.status()}: ${r.url()}`);
    }
  });
  await page.goto(base + '/');
  await page.locator('[data-vtoggle]').waitFor({ state: 'visible' });
  return { ctx, page, errors };
}

async function assign(page, rid, group) {
  const res = await page.evaluate(async ([rid, group]) => {
    const r = await fetch('/rail/virtual-groups', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ op: 'assign', rid, group }) });
    return { status: r.status, body: await r.json() };
  }, [rid, group]);
  assert.equal(res.status, 200, `assign ${rid}: ${JSON.stringify(res)}`);
  assert.equal(res.body.applied, true, `assign ${rid}: ${JSON.stringify(res)}`);
}

async function postOp(page, body) {
  const res = await page.evaluate(async (body) => {
    const r = await fetch('/rail/virtual-groups', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    return { status: r.status, body: await r.json() };
  }, body);
  assert.equal(res.status, 200, `${body.op}: ${JSON.stringify(res)}`);
  assert.equal(res.body.applied, true, `${body.op}: ${JSON.stringify(res)}`);
}

async function createGroup(page, name) {
  await page.locator('[data-vgroup-add]').click();
  await page.locator('[data-vgroup-name-input]').fill(name);
  await page.locator('[data-vgroup-form] button[type="submit"]').click();
  const group = page.locator(`.vgroup[data-vname="${name}"]`);
  await group.waitFor({ state: 'visible' });
  const gid = await group.getAttribute('data-vgroup');
  assert.ok(gid && gid.startsWith('vg-'), `group ${name} id ${gid}`);
  return gid;
}

async function pointOf(locator, frac = 0.5) {
  const box = await locator.boundingBox();
  assert.ok(box, `no box for ${locator}`);
  return { x: box.x + box.width / 2, y: box.y + box.height * frac };
}

async function groupOrder(page, name) {
  return page.evaluate((name) => {
    const group = [...document.querySelectorAll('.vgroup')].find((el) => el.getAttribute('data-vname') === name);
    if (!group) return null;
    return [...group.querySelectorAll('.vg-body .vrow')].map((v) => v.getAttribute('data-vrid'));
  }, name);
}

async function waitGroupOrder(page, name, expected) {
  await waitUntil(`group ${name} order ${expected.join(',')}`, async () => {
    const got = await groupOrder(page, name);
    return { ok: JSON.stringify(got) === JSON.stringify(expected), detail: `got ${JSON.stringify(got)}, want ${JSON.stringify(expected)}` };
  });
}

async function waitNoDropHighlights(page, why) {
  await waitUntil(why, async () => ({
    ok: (await page.locator('.drop-target, .drop-before, .drop-after').count()) === 0 &&
      (await page.locator('.vghost').count()) === 0,
    detail: 'stale drop highlight or ghost left in the rail',
  }));
}

async function waitGroupTarget(page, name, why) {
  await waitUntil(why, async () => ({
    ok: await page.locator(`.vgroup[data-vname="${name}"]`).evaluate((el) => el.classList.contains('drop-target')),
    detail: `group ${name} lacks drop-target`,
  }));
}

async function dragMouse(page, start, end, opts = {}) {
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  const stageX = start.x + (end.x >= start.x ? 8 : -8);
  const stageY = start.y + (end.y >= start.y ? 8 : -8);
  await page.mouse.move(stageX, stageY, { steps: 2 });
  await page.mouse.move(end.x, end.y, { steps: 10 });
  if (opts.beforeUp) await opts.beforeUp();
  if (opts.cancel) await opts.cancel();
  await page.mouse.up();
}

async function measureRail(page) {
  return page.evaluate(() => {
    const rect = (sel) => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const box = el.getBoundingClientRect();
      const cs = getComputedStyle(el);
      return { top: box.top, bottom: box.bottom, height: box.height, width: box.width, padding: cs.padding, margin: cs.marginTop, minHeight: cs.minHeight };
    };
    const rtitle = document.querySelector('.rhd .rtitle');
    const titleLines = (() => {
      if (!rtitle) return 0;
      const range = document.createRange();
      range.selectNodeContents(rtitle);
      return range.getClientRects().length;
    })();
    const vzone = document.querySelector('[data-vzone]');
    const vb = vzone.getBoundingClientRect();
    const firstRws = document.querySelector('.rws');
    const vrowGrip = document.querySelector('.vrow .drgrip');
    const rsGrip = document.querySelector('.rs .drgrip');
    const toggle = document.querySelector('[data-vtoggle]');
    return {
      titleLines,
      rhdHeight: rect('.rhd').height,
      rtitleHeight: rtitle ? rtitle.getBoundingClientRect().height : 0,
      vzoneHeight: vb.height,
      vzoneGap: getComputedStyle(vzone).gap,
      intro: rect('.vzone-intro'),
      addgroup: rect('[data-vgroup-add]'),
      vgHead: rect('.vg-head'),
      vgEmpty: rect('.vg-empty'),
      vsep: rect('[data-vsep]'),
      vzoneAboveFirstRwsGap: firstRws ? firstRws.getBoundingClientRect().top - vb.bottom : null,
      vtoggle: rect('[data-vtoggle]'),
      vtoggleIcon: toggle ? toggle.querySelector('use')?.getAttribute('href') || '' : '',
      vtogglePressed: toggle ? toggle.getAttribute('aria-pressed') : '',
      vrowGripPosition: vrowGrip ? getComputedStyle(vrowGrip).position : '',
      rsGripPosition: rsGrip ? getComputedStyle(rsGrip).position : '',
      rsGripWidth: rsGrip ? getComputedStyle(rsGrip).width : '',
    };
  });
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    if (shots) fs.mkdirSync(shots, { recursive: true });
    const a = await openContext(browser, { theme: 'dark' });
    const b = await openContext(browser, { theme: 'light' });
    const page = a.page;

    // Default OFF and per-browser localStorage persistence.
    assert.equal(await page.locator('[data-vtoggle]').getAttribute('aria-pressed'), 'false');
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.dashboard.railVirtualView')), null);
    assert.equal(await page.locator('[data-vzone]').isVisible(), false);
    await page.locator('[data-vtoggle]').click();
    await page.waitForFunction(() => document.querySelector('.rail-session-panel')?.getAttribute('data-vmode') === 'on');
    assert.equal(await page.locator('[data-vtoggle]').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.evaluate(() => localStorage.getItem('ws.dashboard.railVirtualView')), 'on');
    assert.equal(await page.locator('[data-vzone]').isVisible(), true);
    assert.equal(await b.page.locator('[data-vtoggle]').getAttribute('aria-pressed'), 'false', 'other browser stays OFF');
    await page.reload();
    await page.locator('[data-vtoggle]').waitFor({ state: 'visible' });
    await page.waitForFunction(() => document.querySelector('.rail-session-panel')?.getAttribute('data-vmode') === 'on');

    // Create a group through the inline form.
    await page.locator('[data-vgroup-add]').click();
    await page.locator('[data-vgroup-name-input]').fill('Team');
    await page.locator('[data-vgroup-form] button[type="submit"]').click();
    await page.locator('.vgroup[data-vname="Team"]').waitFor({ state: 'visible' });
    const gid = await page.locator('.vgroup[data-vname="Team"]').getAttribute('data-vgroup');
    assert.ok(gid && gid.startsWith('vg-'));

    // Assign live roots; origin row and physical omission render; other browser
    // keeps its physical presentation across the same SSE full swap.
    await assign(page, 'livesession', gid);
    const vrow = page.locator('.vrow[data-vrid="livesession"]');
    await vrow.waitFor({ state: 'visible' });
    assert.equal(await vrow.locator('.vorg-folder').innerText(), path.basename(await page.evaluate(() => document.querySelector('.rws[data-ws]')?.getAttribute('data-ws') || '')));
    assert.equal(await page.locator('.rs[data-rid="livesession"]').evaluate(el => getComputedStyle(el).display), 'none');
    await b.page.waitForFunction(() => {
      const row = document.querySelector('.rs[data-rid="livesession"]');
      return row && row.hasAttribute('data-vgroup') && getComputedStyle(row).display !== 'none';
    });
    assert.equal(await b.page.locator('.vrow[data-vrid="livesession"]').isVisible(), false);

    // Both roots assigned: the kept physical workspace header shows the assigned
    // placeholder while the virtual card holds origin sublines and hold controls.
    await assign(page, 'boardsession', gid);
    await page.locator('.vrow[data-vrid="boardsession"]').waitFor({ state: 'visible' });

    // Virtual rows expose the shared row menu (context menu and keyboard),
    // resolve their canonical physical row, and list the assignment submenu.
    await page.locator('.vrow[data-vrid="boardsession"]').click({ button: 'right' });
    const vmenu = page.locator('.rmenu');
    await vmenu.waitFor({ state: 'visible' });
    const vtoggle = vmenu.locator('.rmi[aria-haspopup="menu"]').filter({ hasText: 'Assign to virtual group' });
    await vtoggle.waitFor({ state: 'visible' });
    await vtoggle.click();
    const vsub = vmenu.locator('.rmsub:not([hidden])');
    await vsub.waitFor({ state: 'visible' });
    assert.equal(await vsub.locator('.rmi[aria-checked="true"]').innerText(), 'Team');
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => { const m = document.querySelector('.rmenu'); return !m || m.hidden || !m.isConnected; });

    // Rename from a virtual row edits the visible virtual representation, not
    // the hidden physical row, and Escape closes it without stalling the gate.
    await page.locator('.vrow[data-vrid="livesession"]').click({ button: 'right' });
    await vmenu.waitFor({ state: 'visible' });
    await vmenu.locator('.rmi').filter({ hasText: 'Rename' }).first().click();
    await page.locator('.vrow[data-vrid="livesession"] .drinp').waitFor({ state: 'visible' });
    assert.equal(await page.locator('.rs[data-rid="livesession"] .drinp').count(), 0);
    await page.keyboard.press('Escape');
    await page.waitForFunction(() => !document.querySelector('.vrow[data-vrid="livesession"] .drinp'));
    assert.equal(await page.evaluate(() => window.WsRailVirtual.busy()), false);

    // An open group form reports busy and participates in the rail swap gate.
    await page.locator('[data-vgroup-add]').click();
    await page.locator('[data-vgroup-name-input]').fill('Draft');
    assert.equal(await page.evaluate(() => window.WsRailVirtual.busy()), true);
    assert.equal(await page.evaluate(() => typeof window.wsRailRelease), 'function');
    await page.locator('[data-vgroup-form] button[type="button"]').click();
    await page.waitForFunction(() => !document.querySelector('[data-vgroup-form]'));
    assert.equal(await page.evaluate(() => window.WsRailVirtual.busy()), false);
    if (shots) {
      await page.waitForFunction(() => !!document.querySelector('.rws.vassigned .ws-note'));
      await page.locator('#rail').screenshot({ path: path.join(shots, 'rail-virtual-dark.png') });
      await b.page.locator('[data-vtoggle]').click();
      await b.page.locator('.vrow[data-vrid="boardsession"]').waitFor({ state: 'visible' });
      await b.page.locator('#rail').screenshot({ path: path.join(shots, 'rail-virtual-light.png') });
      await b.page.locator('[data-vtoggle]').click();
    }

    // 600ms icon-only hold-to-return with radial ring reveals on hover and
    // returns the root home on release after readiness.
    const hold = vrow.locator('.holdbtn[data-vreturn]');
    assert.equal((await hold.innerText()).trim(), '', 'return control is icon-only');
    assert.ok((await hold.getAttribute('aria-label') || '').length > 0);
    await vrow.hover();
    await page.waitForFunction(() => Number(getComputedStyle(document.querySelector('.vrow[data-vrid="livesession"] .holdbtn')).opacity) > 0.8);
    const box = await hold.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.waitForFunction(() => document.querySelector('.vrow[data-vrid="livesession"] .holdbtn')?.classList.contains('d-hold-active'));
    await page.waitForFunction(() => document.querySelector('.vrow[data-vrid="livesession"] .holdbtn')?.getAttribute('data-hold-state') === 'ready');
    await page.mouse.up();
    await vrow.waitFor({ state: 'detached' });
    await page.waitForFunction(() => getComputedStyle(document.querySelector('.rs[data-rid="livesession"]')).display !== 'none');

    // Group delete uses a 1000ms radial hold with no secondary wsConfirm modal.
    // Track delete POSTs so cancelled/short gestures prove zero requests sent.
    const deletePosts = [];
    const onDeleteReq = (req) => {
      if (req.method() === 'POST' && req.url().includes('/rail/virtual-groups')) {
        try {
          const body = JSON.parse(req.postData() || '{}');
          if (body.op === 'delete') deletePosts.push(body);
        } catch { /* ignore non-json */ }
      }
    };
    page.on('request', onDeleteReq);

    const teamGroup = page.locator(`.vgroup[data-vgroup="${gid}"]`);
    const teamDel = teamGroup.locator(`[data-vgroup-delete="${gid}"]`);
    assert.equal(await teamDel.getAttribute('title'), 'Delete virtual group (hold 1s)');
    assert.equal(await teamDel.getAttribute('aria-label'), 'Delete virtual group (hold 1s)');
    const teamDelStyles = await teamDel.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { position: cs.position, touchAction: cs.touchAction, overflow: cs.overflow };
    });
    assert.equal(teamDelStyles.position, 'relative');
    assert.equal(teamDelStyles.touchAction, 'none');
    assert.equal(teamDelStyles.overflow, 'hidden');
    if (shots) {
      await teamGroup.locator('.vg-head').hover();
      await waitUntil('delete button visible on hover (idle)', async () => ({
        ok: await teamDel.evaluate((el) => Number(getComputedStyle(el).opacity) > 0.9),
        detail: 'delete button not visible on hover',
      }));
      await teamGroup.screenshot({ path: path.join(shots, 'delete-idle-dark.png') });
    }

    // 1) Plain click on non-empty group must NOT delete or open a modal.
    await teamDel.click();
    assert.equal(await page.locator('.ws-confirm').count(), 0, 'no confirmation modal on click');
    assert.equal(await teamGroup.isVisible(), true);
    assert.equal(deletePosts.length, 0, 'plain click must not post delete');

    // 2) Early release on non-empty group cancels cleanly.
    const teamDelPt = await pointOf(teamDel);
    await page.mouse.move(teamDelPt.x, teamDelPt.y);
    await page.mouse.down();
    await waitUntil('delete hold active (early release)', async () => ({
      ok: await teamDel.evaluate((el) => el.getAttribute('data-hold-state') === 'holding' && el.style.getPropertyValue('--d-hold-dur') === '1000ms'),
      detail: 'delete hold did not enter 1000ms holding state',
    }));
    assert.equal(await teamGroup.evaluate((el) => el.classList.contains('d-holding')), true);
    assert.equal(await teamDel.evaluate((el) => getComputedStyle(el).opacity), '1');
    await page.mouse.up();
    await waitUntil('early release clears delete hold state', async () => ({
      ok: await teamDel.evaluate((el) => !el.hasAttribute('data-hold-state') && !el.closest('.vgroup')?.classList.contains('d-holding')),
      detail: 'stale holding state after early release',
    }));
    assert.equal(await teamGroup.isVisible(), true);
    assert.equal(deletePosts.length, 0, 'early release must not post delete');

    // 3) Pointer-leave cancellation on non-empty group cancels cleanly.
    await page.mouse.move(teamDelPt.x, teamDelPt.y);
    await page.mouse.down();
    await waitUntil('delete hold active (leave cancel)', async () => ({
      ok: await teamDel.evaluate((el) => el.getAttribute('data-hold-state') === 'holding'),
      detail: 'delete hold did not start before pointer leave',
    }));
    await page.mouse.move(teamDelPt.x - 80, teamDelPt.y);
    await waitUntil('pointer leave cancels delete hold', async () => ({
      ok: await teamDel.evaluate((el) => !el.hasAttribute('data-hold-state') && !el.closest('.vgroup')?.classList.contains('d-holding')),
      detail: 'pointer leave did not cancel delete hold',
    }));
    await page.mouse.up();
    assert.equal(await teamGroup.isVisible(), true);
    assert.equal(deletePosts.length, 0, 'pointer leave must not post delete');

    // 4) Full 1000ms hold + inside release deletes non-empty group immediately with confirm:true.
    await page.mouse.move(teamDelPt.x, teamDelPt.y);
    await page.mouse.down();
    await waitUntil('delete hold active (full hold)', async () => ({
      ok: await teamDel.evaluate((el) => el.classList.contains('d-hold-active') && el.getAttribute('data-hold-state') === 'holding'),
      detail: 'delete hold did not activate',
    }));
    if (shots) await teamGroup.screenshot({ path: path.join(shots, 'delete-holding-dark.png') });
    await waitUntil('delete hold ready (non-empty)', async () => ({
      ok: await teamDel.evaluate((el) => el.classList.contains('d-hold-ready') && el.getAttribute('data-hold-state') === 'ready'),
      detail: 'delete hold did not reach ready state',
    }));
    assert.equal(await teamDel.evaluate((el) => getComputedStyle(el).opacity), '1');
    if (shots) await teamGroup.screenshot({ path: path.join(shots, 'delete-ready-dark.png') });
    await page.mouse.up();
    assert.equal(await page.locator('.ws-confirm').count(), 0, 'no secondary modal after 1s hold');
    await waitUntil('non-empty group deleted and session returned', async () => ({
      ok: (await page.locator(`.vgroup[data-vgroup="${gid}"]`).count()) === 0 &&
        (await page.locator('.rs[data-rid="boardsession"]').evaluate((el) => getComputedStyle(el).display !== 'none')),
      detail: 'group not removed or boardsession not returned',
    }));
    assert.deepEqual(deletePosts, [{ op: 'delete', id: gid, confirm: true }]);

    // 5) Empty group: plain click & early release do not delete; full 1000ms hold deletes immediately.
    const emptyId = await createGroup(page, 'Empty');
    const emptyGroup = page.locator(`.vgroup[data-vgroup="${emptyId}"]`);
    const emptyDel = emptyGroup.locator(`[data-vgroup-delete="${emptyId}"]`);
    await emptyDel.click();
    assert.equal(await emptyGroup.isVisible(), true);
    assert.equal(deletePosts.length, 1, 'plain click on empty group must not delete');
    const emptyPt = await pointOf(emptyDel);
    await page.mouse.move(emptyPt.x, emptyPt.y);
    await page.mouse.down();
    await waitUntil('empty delete hold active (early)', async () => ({
      ok: await emptyDel.evaluate((el) => el.getAttribute('data-hold-state') === 'holding'),
      detail: 'empty group delete hold did not start',
    }));
    await page.mouse.up();
    assert.equal(await emptyGroup.isVisible(), true);
    assert.equal(deletePosts.length, 1, 'early release on empty group must not delete');
    await page.mouse.move(emptyPt.x, emptyPt.y);
    await page.mouse.down();
    await waitUntil('empty delete hold ready', async () => ({
      ok: await emptyDel.evaluate((el) => el.getAttribute('data-hold-state') === 'ready'),
      detail: 'empty group delete hold did not become ready',
    }));
    await page.mouse.up();
    await waitUntil('empty group deleted', async () => ({
      ok: (await page.locator(`.vgroup[data-vgroup="${emptyId}"]`).count()) === 0,
      detail: 'empty group not removed after 1s hold',
    }));
    assert.deepEqual(deletePosts[1], { op: 'delete', id: emptyId, confirm: true });

    // 6) Keyboard hold: Escape cancels; Enter and Space complete deletion.
    const kbEnterId = await createGroup(page, 'KbEnter');
    const kbEnterGroup = page.locator(`.vgroup[data-vgroup="${kbEnterId}"]`);
    const kbEnterDel = kbEnterGroup.locator(`[data-vgroup-delete="${kbEnterId}"]`);
    await kbEnterDel.focus();
    await page.keyboard.down('Enter');
    await waitUntil('keyboard Enter hold active', async () => ({
      ok: await kbEnterDel.evaluate((el) => el.getAttribute('data-hold-state') === 'holding' && el.closest('.vgroup')?.classList.contains('d-holding')),
      detail: 'Enter did not start delete hold',
    }));
    await page.keyboard.press('Escape');
    await waitUntil('Escape cancels keyboard delete hold', async () => ({
      ok: await kbEnterDel.evaluate((el) => !el.hasAttribute('data-hold-state') && !el.closest('.vgroup')?.classList.contains('d-holding')),
      detail: 'Escape did not cancel keyboard delete hold',
    }));
    await page.keyboard.up('Enter');
    assert.equal(await kbEnterGroup.isVisible(), true);
    assert.equal(deletePosts.length, 2, 'Escape-cancelled keyboard hold must not delete');

    await kbEnterDel.focus();
    await page.keyboard.down('Enter');
    await waitUntil('keyboard Enter hold ready', async () => ({
      ok: await kbEnterDel.evaluate((el) => el.getAttribute('data-hold-state') === 'ready'),
      detail: 'Enter hold did not reach ready',
    }));
    await page.keyboard.up('Enter');
    await waitUntil('keyboard Enter deleted group', async () => ({
      ok: (await page.locator(`.vgroup[data-vgroup="${kbEnterId}"]`).count()) === 0,
      detail: 'Enter hold did not delete group',
    }));
    assert.deepEqual(deletePosts[2], { op: 'delete', id: kbEnterId, confirm: true });

    const kbSpaceId = await createGroup(page, 'KbSpace');
    const kbSpaceDel = page.locator(`[data-vgroup-delete="${kbSpaceId}"]`);
    await kbSpaceDel.focus();
    await page.keyboard.down(' ');
    await waitUntil('keyboard Space hold ready', async () => ({
      ok: await kbSpaceDel.evaluate((el) => el.getAttribute('data-hold-state') === 'ready'),
      detail: 'Space hold did not reach ready',
    }));
    await page.keyboard.up(' ');
    await waitUntil('keyboard Space deleted group', async () => ({
      ok: (await page.locator(`.vgroup[data-vgroup="${kbSpaceId}"]`).count()) === 0,
      detail: 'Space hold did not delete group',
    }));
    assert.deepEqual(deletePosts[3], { op: 'delete', id: kbSpaceId, confirm: true });
    page.off('request', onDeleteReq);

    // Capture light-theme idle, holding, and ready delete states for visual comparison.
    if (shots) {
      await b.page.locator('[data-vtoggle]').click();
      const lgid = await createGroup(b.page, 'LightDel');
      const lgroup = b.page.locator(`.vgroup[data-vgroup="${lgid}"]`);
      const ldel = lgroup.locator(`[data-vgroup-delete="${lgid}"]`);
      await lgroup.locator('.vg-head').hover();
      await waitUntil('light delete button visible on hover', async () => ({
        ok: await ldel.evaluate((el) => Number(getComputedStyle(el).opacity) > 0.9),
        detail: 'light delete button not visible on hover',
      }));
      await lgroup.screenshot({ path: path.join(shots, 'delete-idle-light.png') });
      const lpt = await pointOf(ldel);
      await b.page.mouse.move(lpt.x, lpt.y);
      await b.page.mouse.down();
      await waitUntil('light delete hold active', async () => ({
        ok: await ldel.evaluate((el) => el.getAttribute('data-hold-state') === 'holding'),
        detail: 'light delete hold did not start',
      }));
      await lgroup.screenshot({ path: path.join(shots, 'delete-holding-light.png') });
      await waitUntil('light delete hold ready', async () => ({
        ok: await ldel.evaluate((el) => el.getAttribute('data-hold-state') === 'ready'),
        detail: 'light delete hold did not reach ready',
      }));
      await lgroup.screenshot({ path: path.join(shots, 'delete-ready-light.png') });
      await b.page.mouse.up();
      await waitUntil('light delete group removed', async () => ({
        ok: (await b.page.locator(`.vgroup[data-vgroup="${lgid}"]`).count()) === 0,
        detail: 'light delete group not removed after screenshot hold',
      }));
      await b.page.locator('[data-vtoggle]').click();
    }

    assert.deepEqual(a.errors, [], `browser errors: ${a.errors.join('; ')}`);
    assert.deepEqual(b.errors, [], `browser errors: ${b.errors.join('; ')}`);
    await a.ctx.close();
    await b.ctx.close();

    // Single i-tag .rref toggle, drag-and-drop fixes, compact density.
    {
      const tg = await openContext(browser, { theme: 'dark' });
      const tp = tg.page;
      const toggle = tp.locator('[data-vtoggle]');
      assert.equal(await toggle.evaluate((el) => el.classList.contains('rref')), true, 'toggle is an rref icon button');
      assert.equal(await toggle.locator('use').getAttribute('href'), '#i-tag', 'toggle uses i-tag');
      assert.ok(((await toggle.getAttribute('title')) || '').length > 0, 'toggle has a tooltip');
      assert.equal(await toggle.getAttribute('aria-label'), await toggle.getAttribute('title'));
      await toggle.click();
      await waitUntil('toggle ON via click', async () => ({
        ok: (await toggle.getAttribute('aria-pressed')) === 'true' &&
          (await tp.locator('[data-vzone]').isVisible()) &&
          (await tp.evaluate(() => localStorage.getItem('ws.dashboard.railVirtualView'))) === 'on',
        detail: 'toggle did not turn ON',
      }));
      await toggle.click();
      await waitUntil('toggle OFF via click', async () => ({
        ok: (await toggle.getAttribute('aria-pressed')) === 'false' &&
          !(await tp.locator('[data-vzone]').isVisible()) &&
          (await tp.evaluate(() => localStorage.getItem('ws.dashboard.railVirtualView'))) === 'off',
        detail: 'toggle did not turn OFF',
      }));
      await toggle.focus();
      await tp.keyboard.press('Enter');
      await waitUntil('toggle ON via Enter', async () => ({
        ok: (await toggle.getAttribute('aria-pressed')) === 'true' &&
          (await tp.evaluate(() => localStorage.getItem('ws.dashboard.railVirtualView'))) === 'on',
        detail: 'Enter did not activate toggle',
      }));
      await toggle.focus();
      await tp.keyboard.press('Space');
      await waitUntil('toggle OFF via Space', async () => ({
        ok: (await toggle.getAttribute('aria-pressed')) === 'false' &&
          (await tp.evaluate(() => localStorage.getItem('ws.dashboard.railVirtualView'))) === 'off',
        detail: 'Space did not activate toggle',
      }));
      assert.deepEqual(tg.errors, [], `toggle browser errors: ${tg.errors.join('; ')}`);
      await tg.ctx.close();

      const c = await openContext(browser, { theme: 'dark', locale: 'ko-KR', lang: 'ko' });
      const ip = c.page;
      await ip.locator('[data-vtoggle]').click();
      await waitUntil('interaction view ON', async () => ({
        ok: (await ip.locator('.rail-session-panel').getAttribute('data-vmode')) === 'on',
        detail: 'virtual view did not turn on',
      }));
      await createGroup(ip, 'Alpha');
      assert.equal(await ip.locator('.vgroup[data-vname="Alpha"] [data-vgroup-delete]').getAttribute('title'), '가상 그룹 삭제 (1초 길게 누르기)');
      assert.equal(await ip.locator('.vgroup[data-vname="Alpha"] [data-vgroup-delete]').getAttribute('aria-label'), '가상 그룹 삭제 (1초 길게 누르기)');
      const metricsDark = await measureRail(ip);
      assert.equal(metricsDark.titleLines, 1, `rail title wraps: ${JSON.stringify(metricsDark)}`);
      assert.ok(metricsDark.vzoneHeight < 120, `vzone height ${metricsDark.vzoneHeight} is not compacted`);
      assert.equal(metricsDark.vzoneGap, '4px');
      assert.equal(metricsDark.addgroup.height, 24);
      assert.ok(metricsDark.addgroup.width < 120, `addgroup width ${metricsDark.addgroup.width}`);
      assert.equal(metricsDark.vtoggleIcon, '#i-tag');
      assert.ok(Math.abs(metricsDark.vtoggle.width - 24) <= 0.5 && Math.abs(metricsDark.vtoggle.height - 24) <= 0.5, `toggle size ${JSON.stringify(metricsDark.vtoggle)}`);
      if (shots) await ip.locator('#rail').screenshot({ path: path.join(shots, 'after-dark.png') });

      const lc = await openContext(browser, { theme: 'light', locale: 'ko-KR', lang: 'ko' });
      await lc.page.locator('[data-vtoggle]').click();
      await lc.page.locator('.vgroup[data-vname="Alpha"]').waitFor({ state: 'visible' });
      const metricsLight = await measureRail(lc.page);
      assert.equal(metricsLight.titleLines, 1, `light rail title wraps: ${JSON.stringify(metricsLight)}`);
      assert.ok(metricsLight.vzoneHeight < 120, `light vzone height ${metricsLight.vzoneHeight} is not compacted`);
      assert.equal(metricsLight.vtoggleIcon, '#i-tag');
      if (shots) {
        await lc.page.locator('#rail').screenshot({ path: path.join(shots, 'after-light.png') });
        fs.writeFileSync(path.join(shots, 'after-metrics.json'), JSON.stringify({ dark: metricsDark, light: metricsLight }, null, 2));
      }
      assert.deepEqual(lc.errors, [], `light browser errors: ${lc.errors.join('; ')}`);
      await lc.ctx.close();

      assert.equal(metricsDark.rsGripPosition, 'absolute', 'physical grip position was overridden');
      assert.equal(metricsDark.rsGripWidth, '14px', 'physical grip width was overridden');

      const alphaGroup = ip.locator('.vgroup[data-vname="Alpha"]');
      const rsLive = ip.locator('.rs[data-rid="livesession"]');
      await rsLive.waitFor({ state: 'visible' });

      // Classic physical row-body drag cancels on Escape without stale highlight.
      await dragMouse(ip, await pointOf(rsLive.locator('.rid')), await pointOf(alphaGroup.locator('.vg-body')), {
        beforeUp: async () => waitGroupTarget(ip, 'Alpha', 'classic body drag highlights Alpha'),
        cancel: async () => {
          await ip.keyboard.press('Escape');
          await waitNoDropHighlights(ip, 'classic Escape clears drop highlight');
        },
      });
      await waitUntil('Escape leaves row physical', async () => ({
        ok: (await ip.locator('.vrow[data-vrid="livesession"]').count()) === 0 && await rsLive.isVisible(),
        detail: 'Escape still assigned the row',
      }));

      // Physical .rs row body drag onto an empty .vgroup assigns the row.
      await dragMouse(ip, await pointOf(rsLive.locator('.rid')), await pointOf(alphaGroup.locator('.vg-body')), {
        beforeUp: async () => waitGroupTarget(ip, 'Alpha', 'classic body drag over Alpha'),
      });
      await waitUntil('physical body drag assigns livesession', async () => ({
        ok: await alphaGroup.locator('.vrow[data-vrid="livesession"]').isVisible(),
        detail: 'virtual row missing after body drag',
      }));
      assert.equal(await ip.locator('.rs[data-rid="livesession"]').evaluate((el) => getComputedStyle(el).display), 'none');
      await waitNoDropHighlights(ip, 'classic drop clears highlight');
      await waitGroupOrder(ip, 'Alpha', ['livesession']);

      // Physical .rs grip drag while viewOn assigns through the virtual handler.
      const rsBoard = ip.locator('.rs[data-rid="boardsession"]');
      await rsBoard.hover();
      await dragMouse(ip, await pointOf(rsBoard.locator('.drgrip')), await pointOf(alphaGroup.locator('.vg-body')), {
        beforeUp: async () => {
          await ip.locator('.vghost').waitFor({ state: 'attached' });
          await waitGroupTarget(ip, 'Alpha', 'virtual grip drag highlights Alpha');
        },
      });
      await waitUntil('physical grip drag assigns boardsession', async () => ({
        ok: await alphaGroup.locator('.vrow[data-vrid="boardsession"]').isVisible(),
        detail: 'virtual row missing after grip drag',
      }));
      assert.equal(await ip.locator('.rs[data-rid="boardsession"]').evaluate((el) => getComputedStyle(el).display), 'none');
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);
      await waitNoDropHighlights(ip, 'grip drop clears highlight');
      if (shots) {
        await ip.locator('.vrow[data-vrid="livesession"]').hover();
        await waitUntil('virtual grip visible on hover', async () => ({
          ok: await ip.locator('.vrow[data-vrid="livesession"] .drgrip').evaluate((el) => Number(getComputedStyle(el).opacity) > 0.6),
          detail: 'virtual grip did not reveal on hover',
        }));
        await ip.locator('#rail').screenshot({ path: path.join(shots, 'grip-virtual-dark.png') });
      }
      const vrowGripStyle = await ip.locator('.vrow[data-vrid="livesession"] .drgrip').evaluate((el) => {
        const cs = getComputedStyle(el);
        return { position: cs.position, display: cs.display };
      });
      assert.equal(vrowGripStyle.position, 'static');
      assert.notEqual(vrowGripStyle.display, 'none');
      assert.equal(await ip.locator('.vrow .drgrip[data-drag="1"]').count() > 0, true);

      // Virtual row body drag moves across groups without navigating.
      await createGroup(ip, 'Beta');
      const betaGroup = ip.locator('.vgroup[data-vname="Beta"]');
      const boardRow = alphaGroup.locator('.vrow[data-vrid="boardsession"]');
      await dragMouse(ip, await pointOf(boardRow.locator('.vrow-label')), await pointOf(betaGroup.locator('.vg-body')), {
        beforeUp: async () => {
          await ip.locator('.vghost').waitFor({ state: 'attached' });
          await waitGroupTarget(ip, 'Beta', 'virtual row body drag highlights Beta');
        },
      });
      await waitGroupOrder(ip, 'Beta', ['boardsession']);
      await waitGroupOrder(ip, 'Alpha', ['livesession']);
      assert.equal(new URL(ip.url()).pathname, '/', 'row body drag must not navigate');
      await waitNoDropHighlights(ip, 'virtual body drop clears highlight');

      // Virtual row grip drag reorders across groups with a midpoint marker.
      const betaBoard = betaGroup.locator('.vrow[data-vrid="boardsession"]');
      const liveRow = alphaGroup.locator('.vrow[data-vrid="livesession"]');
      await dragMouse(ip, await pointOf(betaBoard.locator('.drgrip')), await pointOf(liveRow, 0.25), {
        beforeUp: async () => {
          await ip.locator('.vghost').waitFor({ state: 'attached' });
          await waitUntil('drop-before on livesession row', async () => ({
            ok: await liveRow.evaluate((el) => el.classList.contains('drop-before') && el.closest('.vgroup')?.classList.contains('drop-target')),
            detail: 'expected drop-before marker inside highlighted group',
          }));
        },
      });
      await waitGroupOrder(ip, 'Alpha', ['boardsession', 'livesession']);
      await waitGroupOrder(ip, 'Beta', []);
      await waitNoDropHighlights(ip, 'virtual grip drop clears highlight');

      // Virtual row body drag reorders within the same group.
      const alphaBoard = alphaGroup.locator('.vrow[data-vrid="boardsession"]');
      await dragMouse(ip, await pointOf(alphaBoard.locator('.vrow-origin')), await pointOf(liveRow, 0.75), {
        beforeUp: async () => {
          await ip.locator('.vghost').waitFor({ state: 'attached' });
          await waitUntil('drop-after on livesession row', async () => ({
            ok: await liveRow.evaluate((el) => el.classList.contains('drop-after') && el.closest('.vgroup')?.classList.contains('drop-target')),
            detail: 'expected drop-after marker inside highlighted group',
          }));
        },
      });
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);
      await waitNoDropHighlights(ip, 'virtual body reorder clears highlight');

      // A sub-5px press on a virtual grip leaves the order unchanged.
      const gripPoint = await pointOf(alphaGroup.locator('.vrow[data-vrid="livesession"] .drgrip'));
      await ip.mouse.move(gripPoint.x, gripPoint.y);
      await ip.mouse.down();
      await ip.mouse.move(gripPoint.x + 2, gripPoint.y + 1, { steps: 2 });
      assert.equal(await ip.locator('.vghost').count(), 0, 'sub-slop grip press creates no ghost');
      await ip.mouse.up();
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);

      // Dragging a child link inside a virtual row never starts a parent drag.
      await ip.evaluate(() => {
        const row = document.querySelector('.vrow[data-vrid="livesession"]');
        const kids = document.createElement('div');
        kids.className = 'vkids';
        const kid = document.createElement('div');
        kid.className = 'vkid';
        kid.setAttribute('data-vkid', 'child');
        const link = document.createElement('a');
        link.className = 'vkid-lbl';
        link.href = '#child';
        link.textContent = 'child-session';
        link.addEventListener('click', (ev) => ev.preventDefault());
        kid.appendChild(link);
        kids.appendChild(kid);
        row.appendChild(kids);
      });
      const kidPoint = await pointOf(ip.locator('.vrow[data-vrid="livesession"] .vkid-lbl'));
      await ip.mouse.move(kidPoint.x, kidPoint.y);
      await ip.mouse.down();
      await ip.mouse.move(kidPoint.x + 12, kidPoint.y + 12, { steps: 3 });
      assert.equal(await ip.locator('.vghost').count(), 0, 'child row drag must not start parent drag');
      await ip.mouse.up();
      await ip.evaluate(() => document.querySelector('.vrow[data-vrid="livesession"] .vkids')?.remove());
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);

      // A cancelled virtual drag leaves no highlight and posts nothing.
      await dragMouse(ip, await pointOf(alphaGroup.locator('.vrow[data-vrid="livesession"] .vrow-label')), await pointOf(betaGroup.locator('.vg-body')), {
        beforeUp: async () => {
          await ip.locator('.vghost').waitFor({ state: 'attached' });
          await waitGroupTarget(ip, 'Beta', 'virtual drag highlights Beta before cancel');
        },
        cancel: async () => {
          await ip.evaluate(() => document.dispatchEvent(new PointerEvent('pointercancel', { pointerId: 1, pointerType: 'mouse', bubbles: true })));
          await waitNoDropHighlights(ip, 'pointercancel clears virtual highlight');
        },
      });
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);
      await waitGroupOrder(ip, 'Beta', []);

      // Escape cancels a virtual drag cleanly without posting.
      await dragMouse(ip, await pointOf(alphaGroup.locator('.vrow[data-vrid="livesession"] .vrow-label')), await pointOf(betaGroup.locator('.vg-body')), {
        beforeUp: async () => {
          await ip.locator('.vghost').waitFor({ state: 'attached' });
          await waitGroupTarget(ip, 'Beta', 'virtual drag highlights Beta before Escape');
        },
        cancel: async () => {
          await ip.keyboard.press('Escape');
          await waitUntil('Escape clears virtual ghost and highlight', async () => ({
            ok: (await ip.locator('.vghost').count()) === 0 && (await ip.locator('.drop-target, .drop-before, .drop-after').count()) === 0,
            detail: 'virtual drag not cleared after Escape',
          }));
        },
      });
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);
      await waitGroupOrder(ip, 'Beta', []);

      // Sub-5px click on a physical row still navigates and assigns nothing.
      await postOp(ip, { op: 'unassign', rid: 'livesession' });
      await waitUntil('livesession physical again', async () => ({ ok: await rsLive.isVisible(), detail: 'physical row still hidden' }));
      await waitGroupOrder(ip, 'Alpha', ['boardsession']);
      const clickBody = await pointOf(rsLive.locator('.rl'));
      await ip.mouse.move(clickBody.x, clickBody.y);
      await ip.mouse.down();
      await ip.mouse.move(clickBody.x + 2, clickBody.y + 1, { steps: 2 });
      assert.equal(await ip.locator('.vghost').count(), 0, 'sub-slop physical press creates no ghost');
      await Promise.all([
        ip.waitForURL((u) => u.pathname === '/s/livesession'),
        ip.mouse.up(),
      ]);
      await ip.goto(base + '/');
      await ip.locator('[data-vtoggle]').waitFor({ state: 'visible' });
      await waitUntil('view ON after physical click nav', async () => ({
        ok: (await ip.locator('.rail-session-panel').getAttribute('data-vmode')) === 'on',
        detail: 'virtual view lost after navigation',
      }));
      await waitGroupOrder(ip, 'Alpha', ['boardsession']);
      assert.equal(await ip.locator('.vrow[data-vrid="livesession"]').count(), 0, 'sub-slop physical click must not assign');

      // A classic physical row drop released before the queued virtual target
      // read runs keeps the hovered insertion position instead of appending.
      await ip.evaluate(() => { window.__railVirtualHold = window.wsLayoutScheduler.holdFrames(); });
      const alphaBoardRow = ip.locator('.vgroup[data-vname="Alpha"] .vrow[data-vrid="boardsession"]');
      await dragMouse(ip, await pointOf(rsLive.locator('.rid')), await pointOf(alphaBoardRow, 0.25));
      await ip.evaluate(() => { window.__railVirtualHold(); delete window.__railVirtualHold; });
      await waitGroupOrder(ip, 'Alpha', ['livesession', 'boardsession']);
      await waitNoDropHighlights(ip, 'held-frame classic drop clears highlight');
      await postOp(ip, { op: 'unassign', rid: 'livesession' });
      await waitGroupOrder(ip, 'Alpha', ['boardsession']);
      await waitUntil('livesession physical after held-frame drop', async () => ({ ok: await rsLive.isVisible(), detail: 'livesession row still hidden' }));

      // Sub-5px click on a virtual row link still navigates and keeps order.
      const vrowLink = ip.locator('.vrow[data-vrid="boardsession"] .vrow-label');
      await vrowLink.waitFor({ state: 'visible' });
      const clickVrow = await pointOf(vrowLink);
      await ip.mouse.move(clickVrow.x, clickVrow.y);
      await ip.mouse.down();
      await ip.mouse.move(clickVrow.x + 2, clickVrow.y + 1, { steps: 2 });
      assert.equal(await ip.locator('.vghost').count(), 0, 'sub-slop virtual press creates no ghost');
      await Promise.all([
        ip.waitForURL((u) => u.pathname === '/s/boardsession'),
        ip.mouse.up(),
      ]);
      await ip.goto(base + '/');
      await ip.locator('[data-vtoggle]').waitFor({ state: 'visible' });
      await waitUntil('view ON after virtual click nav', async () => ({
        ok: (await ip.locator('.rail-session-panel').getAttribute('data-vmode')) === 'on',
        detail: 'virtual view lost after virtual link navigation',
      }));
      await waitGroupOrder(ip, 'Alpha', ['boardsession']);
      assert.equal(await ip.locator('.vrow[data-vrid="boardsession"]').isVisible(), true);

      // Physical reorder inside .rws still works while viewOn is true.
      await postOp(ip, { op: 'unassign', rid: 'boardsession' });
      await waitUntil('both physical rows visible', async () => ({
        ok: (await ip.locator('.rs[data-rid="livesession"]').isVisible()) && (await ip.locator('.rs[data-rid="boardsession"]').isVisible()),
        detail: 'physical rows not visible',
      }));
      if (shots) {
        await rsLive.hover();
        await waitUntil('physical grip visible on hover', async () => ({
          ok: await rsLive.locator('.drgrip').evaluate((el) => Number(getComputedStyle(el).opacity) > 0.6),
          detail: 'physical grip did not reveal on hover',
        }));
        await ip.locator('#rail').screenshot({ path: path.join(shots, 'grip-physical-dark.png') });
      }
      const physicalOrder = () => ip.evaluate(() => [...document.querySelectorAll('#rlist .rws .rs[data-rid]')].map((el) => el.getAttribute('data-rid')));
      await waitUntil('physical row order present', async () => ({ ok: (await physicalOrder()).length === 2, detail: 'expected two physical rows' }));
      const beforeOrder = await physicalOrder();
      const fromRid = beforeOrder[0];
      const toRid = beforeOrder[1];
      const layoutResp = ip.waitForResponse((r) => r.url().includes('/rail/layout') && r.request().method() === 'POST');
      await dragMouse(ip, await pointOf(ip.locator(`#rlist .rs[data-rid="${fromRid}"] .rid`)), await pointOf(ip.locator(`#rlist .rs[data-rid="${toRid}"]`), 0.75), {
        beforeUp: async () => {
          await waitUntil('physical reorder line shown', async () => ({
            ok: await ip.locator('.rdrop').evaluate((el) => !el.hidden).catch(() => false),
            detail: 'physical drop line not shown while viewOn',
          }));
        },
      });
      const layoutBody = await (await layoutResp).json();
      assert.equal(layoutBody.applied, true, `physical reorder response: ${JSON.stringify(layoutBody)}`);
      await waitUntil('physical rows reordered under viewOn', async () => {
        const got = await physicalOrder();
        return { ok: JSON.stringify(got) === JSON.stringify([toRid, fromRid]), detail: `got ${JSON.stringify(got)}` };
      });
      assert.equal(await ip.locator('.rail-session-panel').getAttribute('data-vmode'), 'on');
      assert.equal(await ip.locator('.vrow').count(), 0, 'physical reorder must not create virtual rows');
      assert.deepEqual(c.errors, [], `interaction browser errors: ${c.errors.join('; ')}`);
      await c.ctx.close();
    }

    // Reduced motion keeps a static ring (no progress animation).
    const rm = await openContext(browser, { reducedMotion: 'reduce' });
    await rm.page.locator('[data-vtoggle]').click();
    await rm.page.locator('[data-vgroup-add]').click();
    await rm.page.locator('[data-vgroup-name-input]').fill('RM');
    await rm.page.locator('[data-vgroup-form] button[type="submit"]').click();
    await rm.page.locator('.vgroup[data-vname="RM"]').waitFor({ state: 'visible' });
    const rmid = await rm.page.locator('.vgroup[data-vname="RM"]').getAttribute('data-vgroup');
    await assign(rm.page, 'livesession', rmid);
    const rmRow = rm.page.locator('.vrow[data-vrid="livesession"]');
    await rmRow.waitFor({ state: 'visible' });
    const rmBtn = rmRow.locator('.holdbtn');
    await rmRow.hover();
    const rmBox = await rmBtn.boundingBox();
    await rm.page.mouse.move(rmBox.x + rmBox.width / 2, rmBox.y + rmBox.height / 2);
    await rm.page.mouse.down();
    await rm.page.waitForFunction(() => document.querySelector('.vrow[data-vrid="livesession"] .holdbtn')?.classList.contains('d-hold-active'));
    const anim = await rm.page.evaluate(() => getComputedStyle(document.querySelector('.vrow[data-vrid="livesession"] .holdbtn'), '::after').animationName);
    assert.equal(anim, 'none', 'reduced motion disables ring animation');
    await rm.page.mouse.up();
    const rmDel = rm.page.locator(`[data-vgroup-delete="${rmid}"]`);
    const rmDelPt = await pointOf(rmDel);
    await rm.page.mouse.move(rmDelPt.x, rmDelPt.y);
    await rm.page.mouse.down();
    await waitUntil('reduced motion delete hold active', async () => ({
      ok: await rmDel.evaluate((el) => el.classList.contains('d-hold-active')),
      detail: 'reduced motion delete hold did not activate',
    }));
    const delAnim = await rmDel.evaluate((el) => getComputedStyle(el, '::before').animationName);
    assert.equal(delAnim, 'none', 'reduced motion disables delete radial animation');
    await rm.page.keyboard.press('Escape');
    await rm.page.mouse.up();
    assert.deepEqual(rm.errors, [], `reduced-motion browser errors: ${rm.errors.join('; ')}`);
    await rm.ctx.close();

    console.log('PASS: virtual groups browser toggle/localStorage, create, assign/SSE, origin, virtual row menu, virtual rename, form busy gate, physical omission, hold-return, 1s radial hold-to-delete (pointer/leave/early/keyboard/empty/non-empty/reduced-motion), i-tag toggle keyboard, classic/virtual drag-and-drop, sub-slop click navigation, physical reorder under viewOn, compact density');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
