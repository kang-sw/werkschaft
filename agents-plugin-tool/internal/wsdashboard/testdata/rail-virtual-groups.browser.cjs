// Run by TestRailVirtualGroupsBrowser against disposable fixture sessions.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const [base, shots] = process.argv.slice(2);

async function openContext(browser, opts = {}) {
  const ctx = await browser.newContext({
    viewport: { width: 1680, height: 1000 },
    deviceScaleFactor: 1,
    locale: 'en-US',
    colorScheme: opts.theme || 'dark',
    reducedMotion: opts.reducedMotion || 'no-preference',
  });
  await ctx.addCookies([
    { name: 'ws_dashboard_theme', value: opts.theme || 'dark', url: base },
    { name: 'ws_dashboard_lang', value: 'en', url: base },
  ]);
  const page = await ctx.newPage();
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

    // Group delete requires confirmation and returns empty-group state cleanly.
    await page.locator(`[data-vgroup-delete="${gid}"]`).click();
    const confirm = page.locator('.ws-confirm button.danger');
    await confirm.waitFor({ state: 'visible' });
    assert.equal((await confirm.innerText()).trim(), 'Delete group');
    await confirm.click();
    await page.waitForFunction((g) => !document.querySelector(`.vgroup[data-vgroup="${g}"]`), gid);
    await page.waitForFunction(() => getComputedStyle(document.querySelector('.rs[data-rid="boardsession"]')).display !== 'none');
    assert.deepEqual(a.errors, [], `browser errors: ${a.errors.join('; ')}`);
    assert.deepEqual(b.errors, [], `browser errors: ${b.errors.join('; ')}`);
    await a.ctx.close();
    await b.ctx.close();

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
    assert.deepEqual(rm.errors, [], `reduced-motion browser errors: ${rm.errors.join('; ')}`);
    await rm.ctx.close();

    console.log('PASS: virtual groups browser toggle/localStorage, create, assign/SSE, origin, virtual row menu, virtual rename, form busy gate, physical omission, hold-return, delete confirmation, reduced motion');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
