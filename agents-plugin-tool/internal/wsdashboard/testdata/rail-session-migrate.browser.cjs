// TestRailSessionMigrateBrowser: real served dashboard + synthetic
// SessionMigrationJobs bridge with a paused fold. All state transitions arrive
// through the daemon's real broker/rail stream and a test control server.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { applyDefaultTimeouts } = require('../../wstestutil/js/testwait.cjs');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, controlBase, shots, cfgRaw] = process.argv.slice(2);
const cfg = JSON.parse(cfgRaw);
const row = id => `#r-rail .rs[data-rid="${id}"]`;
const menu = '.rpop.rmenu:not([hidden])';
const dlg = '.rmigdlg';
const activeFrame = page => page.frameLocator('iframe.sframe.on');

async function shot(page, name) {
  if (!shots) return;
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name + '.png') });
}

async function control(route, body) {
  const res = await fetch(controlBase + route, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {}),
  });
  if (!res.ok) throw new Error(`control ${route} ${res.status}: ${await res.text()}`);
}

async function showRail(page) {
  await page.locator(row('samelead')).waitFor({ state: 'attached' });
  if (!await page.locator(row('samelead')).isVisible()) {
    await page.locator('#railbtn').click();
    await page.locator(row('samelead')).waitFor();
  }
}

async function openMenu(page, id) {
  await showRail(page);
  await page.locator(row(id) + ' .rid').click({ button: 'right' });
  await page.locator(menu).waitFor();
}

async function openDialog(page, id, kind) {
  await openMenu(page, id);
  const index = kind === 'clone' ? 1 : 0;
  const item = page.locator(menu + ' .rmmig').nth(index);
  await item.waitFor();
  await item.click();
  await page.locator(dlg).waitFor();
  await page.waitForFunction(() => {
    const d = document.querySelector('.rmigdlg');
    if (!d || !d.open) return false;
    return !!d.querySelector('.rdfacts .rdfact') && !!d.querySelector('.rmig-field:not([hidden]) select.rmig-sel option');
  });
}

function visibleSelect(page) {
  return page.locator(dlg + ' .rmig-field:not([hidden]) select.rmig-sel').first();
}

async function waitReady(page, mode) {
  await page.locator(dlg + ' .rdfacts .rdfact.ok').waitFor();
  if (mode === 'move') {
    await page.waitForFunction(() => {
      const b = document.querySelector('.rmigdlg .rdrow button.danger');
      return !!b && !b.disabled && b.getAttribute('data-hold-mode') === 'bar';
    });
  } else {
    await page.waitForFunction(() => {
      const b = document.querySelector('.rmigdlg .rdrow button.go');
      return !!b && !b.disabled && !b.hidden;
    });
  }
}

async function submitClone(page) {
  const response = page.waitForResponse(r => r.url().endsWith('/rail/sessions/migrate') && r.request().method() === 'POST');
  const request = page.waitForRequest(r => r.url().endsWith('/rail/sessions/migrate') && r.method() === 'POST');
  await page.locator(dlg + ' .rdrow button.go').click();
  const [resp, req] = await Promise.all([response, request]);
  return { resp, req, body: await resp.json() };
}

async function submitMoveHold(page) {
  const button = page.locator(dlg + ' .rdrow button.danger');
  await button.focus();
  await page.keyboard.down('Space');
  await page.locator(dlg + ' .rdrow button.danger[data-hold-state="ready"]').waitFor();
  const response = page.waitForResponse(r => r.url().endsWith('/rail/sessions/migrate') && r.request().method() === 'POST');
  const request = page.waitForRequest(r => r.url().endsWith('/rail/sessions/migrate') && r.method() === 'POST');
  await page.keyboard.up('Space');
  const [resp, req] = await Promise.all([response, request]);
  return { resp, req, body: await resp.json() };
}

async function waitDialogClosed(page) {
  await page.waitForFunction(() => {
    const d = document.querySelector('.rmigdlg');
    return !d || !d.open;
  });
}

async function waitRailRow(page, id, status, key) {
  await page.waitForFunction(({ sel, status, key }) => {
    const r = document.querySelector(sel);
    return !!r &&
      r.getAttribute('data-migration-status') === status &&
      r.getAttribute('data-migration-key') === key &&
      !!r.querySelector('.migst');
  }, { sel: row(id), status, key });
}

async function openRowOnDemand(page, id) {
  await page.locator(row(id) + ' .rl').click();
  await page.waitForFunction(rid => location.pathname === '/s/' + rid, id);
  await activeFrame(page).locator('#migration-state').waitFor();
}

async function waitFrameGrid(page) {
  await activeFrame(page).locator('#grid').waitFor();
}

async function setFrameMarker(page, value) {
  await activeFrame(page).locator('html').evaluate((el, v) => {
    el.ownerDocument.defaultView.__wsMigMarker = v;
  }, value);
}

async function frameMarker(page) {
  return activeFrame(page).locator('html').evaluate(el => el.ownerDocument.defaultView.__wsMigMarker);
}

function view(source, destination, job, status, mode, label, extra = {}) {
  return {
    job_id: job,
    source_reply_id: source,
    reply_id: destination,
    root: source === 'crosslead' || source === 'movelead' || source === 'legacylead' ? cfg.cross_root : cfg.source_root,
    label,
    status,
    mode,
    ...extra,
  };
}

function isMigrateRequest(r) {
  return new URL(r.url).pathname.startsWith('/rail/sessions/migrate');
}

(async () => {
  const browser = await chromium.launch({ headless: true });
  const errors = [];
  let page = null;
  try {
    const context = await browser.newContext({
      viewport: { width: 1680, height: 980 },
      locale: 'en-US',
      colorScheme: 'light',
      reducedMotion: 'reduce',
    });
    await context.addCookies([
      { name: 'ws_dashboard_lang', value: 'en', url: base },
      { name: 'ws_dashboard_theme', value: 'light', url: base },
    ]);
    page = await context.newPage();
    applyDefaultTimeouts(page);
    const requests = [];
    const wsUrls = [];
    page.on('request', req => requests.push({ method: req.method(), url: req.url() }));
    page.on('websocket', ws => wsUrls.push(ws.url()));
    page.on('pageerror', e => { errors.push(e.message); console.error('PAGE ERROR:', e.message); });

    // --- 1. Default same-root Clone: unified modal, paused fold, refresh,
    // on-demand preparing row and active destination handoff. ---
    await page.goto(base + '/s/samelead');
    await page.locator(row('samelead')).waitFor();
    await page.waitForFunction(() => !!window.WsRailMigrate);
    await waitFrameGrid(page);
    const sameStart = page.url();
    assert.equal(sameStart, base + '/s/samelead');
    await page.evaluate(() => { window.__migNavMarker = 'keep'; });
    await shot(page, 'same-01-source');

    await openDialog(page, 'samelead', 'clone');
    const wsSel = visibleSelect(page);
    await page.waitForFunction(root => {
      const d = document.querySelector('.rmigdlg');
      const s = d && d.querySelector('.rmig-field:not([hidden]) select.rmig-sel');
      return !!s && [...s.options].some(o => o.value === root) && s.value === root && !!d.querySelector('.rdfacts .rdfact.ok');
    }, cfg.source_root);
    assert.equal(await wsSel.inputValue(), cfg.source_root, 'Clone defaults to the current workspace root');
    assert.match(await page.locator(dlg + ' .rdnote').textContent(), /same workspace or worktree/i, 'in-place Clone wording');
    await shot(page, 'same-02-dialog');
    const migBeforeSame = requests.filter(isMigrateRequest).length;
    const sameAdmit = await submitClone(page);
    assert.equal(sameAdmit.resp.status(), 200);
    assert.deepEqual(sameAdmit.req.postDataJSON(), { reply_id: 'samelead', mode: 'clone', target_root: cfg.source_root });
    assert.equal(sameAdmit.body.reply_id, 'inplacesame');
    assert.equal(sameAdmit.body.job_id, 'same-job');
    assert.equal(sameAdmit.body.status, 'preparing');
    assert.equal(sameAdmit.body.url, '/s/inplacesame');
    await waitDialogClosed(page);
    assert.equal(page.url(), sameStart, 'async Clone admission preserves the current view URL');
    assert.equal(await page.evaluate(() => window.__migNavMarker), 'keep', 'async Clone admission does not reload the shell');
    assert.equal(requests.filter(isMigrateRequest).length, migBeforeSame + 1, 'admission performs no polling');

    await waitRailRow(page, 'inplacesame', 'preparing', 'rail.mig.preparing');
    assert.equal(await page.locator(row('inplacesame')).getAttribute('data-migration-destination'), 'inplacesame');
    assert.equal(await page.locator(row('inplacesame') + ' .migst').textContent(), 'Preparing…');
    await shot(page, 'same-03-preparing-rail');

    await openRowOnDemand(page, 'inplacesame');
    const sameDestUrl = page.url();
    assert.equal(sameDestUrl, base + '/s/inplacesame');
    const frame = activeFrame(page);
    await frame.locator('#migration-state[data-migration-placeholder="1"][data-migration-status="preparing"][data-migration-job="same-job"]').waitFor();
    assert.equal(await frame.locator('#migration-state .migst').textContent(), 'Preparing…');
    await setFrameMarker(page, 'keep');
    await shot(page, 'same-04-preparing-page');

    // Refresh during the paused preparing fold keeps the destination URL/state.
    await page.reload();
    await page.locator(row('inplacesame')).waitFor();
    await frame.locator('#migration-state[data-migration-placeholder="1"][data-migration-status="preparing"]').waitFor();
    assert.equal(page.url(), sameDestUrl);
    assert.equal(await frame.locator('#migration-state .migst').textContent(), 'Preparing…');
    assert.equal(await page.locator(row('inplacesame')).getAttribute('data-migration-key'), 'rail.mig.preparing');
    await setFrameMarker(page, 'keep');
    await shot(page, 'same-05-refreshed-preparing');

    // Summarizing arrives through the real broker without polling or reload.
    const migBeforeSummary = requests.filter(isMigrateRequest).length;
    const pageReqsBeforeSummary = requests.filter(r => new URL(r.url).pathname === '/s/inplacesame').length;
    await control('/views', { views: [view('samelead', 'inplacesame', 'same-job', 'summarizing', 'clone', 'Same Lead Clone')] });
    await frame.locator('#migration-state[data-migration-status="summarizing"]').waitFor();
    assert.equal(await frame.locator('#migration-state .migst').textContent(), 'Summarizing…');
    assert.equal(await frameMarker(page), 'keep', 'paused fold status updates without reload');
    assert.equal(requests.filter(isMigrateRequest).length, migBeforeSummary, 'no polling or status route during the paused fold');
    assert.equal(requests.filter(r => new URL(r.url).pathname === '/s/inplacesame').length, pageReqsBeforeSummary, 'no page polling during the paused fold');
    assert.equal(page.url(), sameDestUrl);
    await shot(page, 'same-06-summarizing');

    // Destination becomes indexed and completes: same-URL handoff to the real page.
    await control('/register', { reply_id: 'inplacesame', root: cfg.source_root, label: 'Same Lead Clone' });
    await control('/views', { views: [view('samelead', 'inplacesame', 'same-job', 'completed', 'clone', 'Same Lead Clone')] });
    await page.waitForFunction(() => {
      const d = document.querySelector('iframe.sframe.on')?.contentDocument;
      const el = d && d.documentElement;
      return !!el && el.getAttribute('data-rid') === 'inplacesame' && !d.querySelector('#migration-state');
    });
    assert.equal(page.url(), sameDestUrl, 'completion keeps the destination URL');
    assert.match(await frame.locator('#r-head').textContent(), /Same Lead Clone/);
    await page.waitForFunction(sel => {
      const r = document.querySelector(sel);
      return !!r && r.getAttribute('data-migration-status') === 'completed' && !r.querySelector('.migst');
    }, row('inplacesame'));
    await shot(page, 'same-07-active-destination');

    // --- 2. Cross-root Clone: async modal closes, view URL stays. ---
    await page.goto(base + '/s/crosslead');
    await page.locator(row('crosslead')).waitFor();
    await waitFrameGrid(page);
    const crossStart = page.url();
    await page.evaluate(() => { window.__crossMarker = 'keep'; });
    await openDialog(page, 'crosslead', 'clone');
    await visibleSelect(page).selectOption(cfg.cross_root);
    await waitReady(page, 'clone');
    const crossAdmit = await submitClone(page);
    assert.equal(crossAdmit.resp.status(), 200);
    assert.deepEqual(crossAdmit.req.postDataJSON(), { reply_id: 'crosslead', mode: 'clone', target_root: cfg.cross_root });
    assert.equal(crossAdmit.body.reply_id, 'crossdest');
    assert.equal(crossAdmit.body.job_id, 'cross-job');
    assert.equal(crossAdmit.body.status, 'preparing');
    await waitDialogClosed(page);
    assert.equal(page.url(), crossStart, 'cross-root Clone admission preserves the current view URL');
    assert.equal(await page.evaluate(() => window.__crossMarker), 'keep');
    await waitRailRow(page, 'crossdest', 'preparing', 'rail.mig.preparing');
    await shot(page, 'cross-01-preparing');
    await control('/views', { views: [view('crosslead', 'crossdest', 'cross-job', 'summarizing', 'clone', 'Cross Lead Copy')] });
    await waitRailRow(page, 'crossdest', 'summarizing', 'rail.mig.summarizing');
    assert.equal(page.url(), crossStart);
    assert.equal(await page.evaluate(() => window.__crossMarker), 'keep');
    await control('/register', { reply_id: 'crossdest', root: cfg.cross_root, label: 'Cross Lead Copy' });
    await control('/views', { views: [view('crosslead', 'crossdest', 'cross-job', 'completed', 'clone', 'Cross Lead Copy')] });
    await page.waitForFunction(sel => {
      const r = document.querySelector(sel);
      return !!r && r.getAttribute('data-migration-status') === 'completed' && !r.querySelector('.migst');
    }, row('crossdest'));
    assert.equal(page.url(), crossStart, 'cross-root Clone completion does not navigate the current view');
    assert.equal(await page.evaluate(() => window.__crossMarker), 'keep');
    await shot(page, 'cross-02-completed');

    // --- 3. Cross-root Move while viewing the source: modal closes, view URL
    // stays, source completion appears in place with a destination link, and
    // retirement reloads the same URL into the completion placeholder. ---
    await page.goto(base + '/s/movelead');
    await page.locator(row('movelead')).waitFor();
    await waitFrameGrid(page);
    const moveStart = page.url();
    await page.evaluate(() => { window.__moveMarker = 'keep'; });
    await openDialog(page, 'movelead', 'move');
    const current = await visibleSelect(page).locator(`option[value="${cfg.source_root}"]`).evaluate(o => ({ disabled: o.disabled, text: o.textContent }));
    assert.equal(current.disabled, true, 'Move disables the same-root workspace');
    assert.match(current.text, /Move requires a different/);
    await visibleSelect(page).selectOption(cfg.cross_root);
    await waitReady(page, 'move');
    await shot(page, 'move-01-dialog');
    const moveAdmit = await submitMoveHold(page);
    assert.equal(moveAdmit.resp.status(), 200);
    assert.deepEqual(moveAdmit.req.postDataJSON(), { reply_id: 'movelead', mode: 'move', target_root: cfg.cross_root });
    assert.equal(moveAdmit.body.reply_id, 'movedest');
    assert.equal(moveAdmit.body.job_id, 'move-job');
    assert.equal(moveAdmit.body.status, 'preparing');
    assert.equal(moveAdmit.body.source_retired, false);
    await waitDialogClosed(page);
    assert.equal(page.url(), moveStart, 'async Move admission preserves the current view URL');
    assert.equal(await page.evaluate(() => window.__moveMarker), 'keep');
    await page.waitForFunction(({ src, dst }) => {
      const s = document.querySelector(src);
      const d = document.querySelector(dst);
      return !!s && s.getAttribute('data-migration-for-source') === '1' &&
        s.getAttribute('data-migration-status') === 'preparing' &&
        !!d && d.getAttribute('data-migration-status') === 'preparing';
    }, { src: row('movelead'), dst: row('movedest') });
    const mframe = activeFrame(page);
    await mframe.locator('#migration-state[data-migration-for-source="1"][data-migration-status="preparing"]').waitFor();
    await shot(page, 'move-02-preparing');

    await control('/register', { reply_id: 'movedest', root: cfg.cross_root, label: 'Move Lead Moved' });
    await control('/views', { views: [view('movelead', 'movedest', 'move-job', 'completed', 'move', 'Move Lead Moved')] });
    await mframe.locator('#migration-state[data-migration-for-source="1"][data-migration-status="completed"] a.migopen').waitFor();
    const movedLink = mframe.locator('#migration-state a.migopen');
    assert.equal(await movedLink.getAttribute('href'), '/s/movedest');
    assert.match(await movedLink.textContent(), /Open destination/);
    assert.match(await mframe.locator('#migration-state .migst').textContent(), /Moved/);
    assert.equal(page.url(), moveStart, 'Move source completion does not force navigation');
    assert.equal(await page.evaluate(() => window.__moveMarker), 'keep', 'source completion updates in place');
    await shot(page, 'move-03-source-completed');

    await control('/retire', { reply_id: 'movelead' });
    await page.waitForFunction(() => {
      const d = document.querySelector('iframe.sframe.on')?.contentDocument;
      if (!d) return false;
      const st = d.querySelector('#migration-state[data-migration-placeholder="1"][data-migration-for-source="1"][data-migration-status="completed"]');
      return !!st && st.querySelector('a.migopen[href="/s/movedest"]') !== null;
    });
    assert.equal(page.url(), moveStart, 'retired Move source keeps its URL');
    assert.equal(await activeFrame(page).locator('#migration-state a.migopen').getAttribute('href'), '/s/movedest');
    await shot(page, 'move-04-source-retired');

    // --- 4. Terminal failure and cancellation after admission. ---
    async function terminalScenario(source, dest, job, label, status, statusText) {
      await page.goto(base + '/s/' + source);
      await page.locator(row(source)).waitFor();
      await waitFrameGrid(page);
      const sourceUrl = page.url();
      await page.evaluate(() => { window.__terminalMarker = 'keep'; });
      await openDialog(page, source, 'clone');
      await waitReady(page, 'clone');
      const admitted = await submitClone(page);
      assert.equal(admitted.resp.status(), 200);
      assert.equal(admitted.body.reply_id, dest);
      await waitDialogClosed(page);
      assert.equal(page.url(), sourceUrl);
      assert.equal(await page.evaluate(() => window.__terminalMarker), 'keep');
      await waitRailRow(page, dest, 'preparing', 'rail.mig.preparing');
      await openRowOnDemand(page, dest);
      const destUrl = page.url();
      const frame = activeFrame(page);
      await frame.locator('#migration-state[data-migration-status="preparing"]').waitFor();
      await setFrameMarker(page, 'keep');
      await control('/views', { views: [view(source, dest, job, status, 'clone', label)] });
      await frame.locator(`#migration-state[data-migration-status="${status}"]`).waitFor();
      assert.equal(await frame.locator('#migration-state .migst').textContent(), statusText);
      assert.equal(await frameMarker(page), 'keep', `${status} updates in place without reload`);
      assert.equal(page.url(), destUrl, `${status} does not navigate`);
      await page.waitForFunction(({ dest, status }) => {
        const abort = document.querySelector(`#r-rail span[data-migration-abort][data-migration-destination="${dest}"]`);
        return !!abort && abort.getAttribute('data-migration-status') === status && !document.querySelector(`#r-rail .rs[data-rid="${dest}"]`);
      }, { dest, status });
      await shot(page, 'terminal-' + status);
    }
    await terminalScenario('faillead', 'faildest', 'fail-job', 'Failed Lead', 'failed', 'Could not move or clone the session.');
    await terminalScenario('cancellead', 'canceldest', 'cancel-job', 'Canceled Lead', 'canceled', 'Canceled');

    // --- 5. Immediate 409 refusal keeps the modal open with its banner. ---
    await page.goto(base + '/s/refuselead');
    await page.locator(row('refuselead')).waitFor();
    await waitFrameGrid(page);
    const refuseUrl = page.url();
    await openDialog(page, 'refuselead', 'clone');
    await waitReady(page, 'clone');
    const refuseResponse = page.waitForResponse(r => r.url().endsWith('/rail/sessions/migrate') && r.request().method() === 'POST');
    await page.locator(dlg + ' .rdrow button.go').click();
    const refused = await refuseResponse;
    assert.equal(refused.status(), 409);
    await page.waitForFunction(() => {
      const d = document.querySelector('.rmigdlg');
      const e = d && d.querySelector('.rdmsg');
      return !!d && d.open && !!e && !e.hidden && e.textContent.trim().length > 0;
    });
    assert.equal(page.url(), refuseUrl, 'refused admission keeps the current view');
    await shot(page, 'refusal-dialog');
    await page.locator(dlg + ' .rdrow button.pbtn:not(.go):not(.danger):not(.rmig-recheck)').click();
    await waitDialogClosed(page);

    // --- 6. Legacy synchronous response keeps URL navigation fallback. ---
    await page.goto(base + '/s/legacylead');
    await page.locator(row('legacylead')).waitFor();
    await waitFrameGrid(page);
    await openDialog(page, 'legacylead', 'clone');
    await visibleSelect(page).selectOption(cfg.cross_root);
    await waitReady(page, 'clone');
    const legacy = await submitClone(page);
    assert.equal(legacy.resp.status(), 200);
    assert.equal(legacy.body.reply_id, 'legacydest');
    assert.equal(legacy.body.url, '/s/legacydest');
    assert.equal(legacy.body.job_id, undefined, 'legacy response has no async job fields');
    assert.equal(legacy.body.status, undefined);
    await waitDialogClosed(page);
    await page.waitForFunction(() => location.pathname === '/s/legacydest');
    await page.waitForFunction(() => {
      const d = document.querySelector('iframe.sframe.on')?.contentDocument;
      const el = d && d.documentElement;
      return !!el && el.getAttribute('data-rid') === 'legacydest' && !d.querySelector('#migration-state');
    });
    assert.match(await activeFrame(page).locator('#r-head').textContent(), /Legacy Destination/);
    assert.equal(await page.locator(row('legacydest') + ' .migst').count(), 0);
    await shot(page, 'legacy-01-navigated');

    // --- 7. Network contract: POST-only migration routes, no polling or
    // dedicated status route, and the broker stream was used. ---
    const migrate = requests.filter(isMigrateRequest);
    assert.ok(migrate.length > 0);
    for (const r of migrate) {
      assert.equal(r.method, 'POST', 'migration route is POST-only: ' + r.url);
      const p = new URL(r.url).pathname;
      assert.ok(p === '/rail/sessions/migrate' || p === '/rail/sessions/migrate/preview', 'unexpected migration route: ' + p);
    }
    assert.equal(migrate.filter(r => new URL(r.url).pathname === '/rail/sessions/migrate/preview').length, 7, 'one preview per opened dialog, no polling');
    assert.equal(migrate.filter(r => new URL(r.url).pathname === '/rail/sessions/migrate').length, 7, 'one execute per submitted migration, no polling');
    assert.ok(wsUrls.some(u => u.includes('/rail/events')), 'rail stream connected: ' + JSON.stringify(wsUrls));
    assert.deepEqual(errors, []);
    console.log('PASS: same-root/default Clone, cross-root Clone/Move, paused refresh, active destination, Move source in place, failure/cancel/refusal, legacy URL, no polling/status route');
  } catch (err) {
    console.error(JSON.stringify({
      url: page ? page.url() : '',
      errors,
      shots,
    }));
    throw err;
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exit(1); });
